package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/example/ledgerflow/internal/domain"
	transactionservice "github.com/example/ledgerflow/internal/transaction"
)

type Handler struct{ service *transactionservice.Service }

func NewHandler(service *transactionservice.Service) http.Handler {
	h := &Handler{service: service}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/transactions", h.createTransaction)
	mux.HandleFunc("POST /api/v1/refunds", h.createRefund)
	mux.HandleFunc("GET /api/v1/transactions", h.listTransactions)
	mux.HandleFunc("GET /api/v1/transactions/{id}", h.getTransaction)
	mux.HandleFunc("GET /api/v1/health", h.health)
	return recoverPanic(requestLog(mux))
}

func (h *Handler) createRefund(w http.ResponseWriter, r *http.Request) {
	var input domain.CreateRefund
	input.IdempotencyKey = r.Header.Get("Idempotency-Key")
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}
	created, wasCreated, validationErrors, err := h.service.CreateRefund(r.Context(), input)
	if len(validationErrors) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "request validation failed", validationErrors)
		return
	}
	switch {
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", err.Error(), nil)
		return
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "original transaction not found", nil)
		return
	case errors.Is(err, domain.ErrOriginalNotCompleted), errors.Is(err, domain.ErrRefundExceedsAmount):
		writeError(w, http.StatusConflict, "refund_conflict", errors.Unwrap(err).Error(), nil)
		return
	case errors.Is(err, domain.ErrCurrencyMismatch):
		writeError(w, http.StatusUnprocessableEntity, "currency_mismatch", errors.Unwrap(err).Error(), nil)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to create refund", nil)
		return
	}
	status := http.StatusOK
	if wasCreated {
		status = http.StatusCreated
	}
	writeJSON(w, status, created)
}

func (h *Handler) createTransaction(w http.ResponseWriter, r *http.Request) {
	var input domain.CreateTransaction
	input.IdempotencyKey = r.Header.Get("Idempotency-Key")
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}
	created, wasCreated, validationErrors, err := h.service.Create(r.Context(), input)
	if len(validationErrors) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "request validation failed", validationErrors)
		return
	}
	if errors.Is(err, domain.ErrIdempotencyConflict) {
		writeError(w, http.StatusConflict, "idempotency_conflict", err.Error(), nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to create transaction", nil)
		return
	}
	status := http.StatusOK
	if wasCreated {
		status = http.StatusCreated
	}
	writeJSON(w, status, created)
}

func (h *Handler) getTransaction(w http.ResponseWriter, r *http.Request) {
	item, err := h.service.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "transaction not found", nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to load transaction", nil)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	limit, err := parseIntQuery(r, "limit")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query", err.Error(), nil)
		return
	}
	offset, err := parseIntQuery(r, "offset")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query", err.Error(), nil)
		return
	}
	page, validationErrors, err := h.service.List(r.Context(), domain.ListFilter{
		Status: r.URL.Query().Get("status"), Type: r.URL.Query().Get("type"), Limit: limit, Offset: offset,
	})
	if len(validationErrors) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "query validation failed", validationErrors)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to list transactions", nil)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Health(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy", "database": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "healthy", "database": "available"})
}

type apiError struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields,omitempty"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message string, fields map[string]string) {
	response := apiError{}
	response.Error.Code = code
	response.Error.Message = message
	response.Error.Fields = fields
	writeJSON(w, status, response)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

func parseIntQuery(r *http.Request, key string) (int, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return parsed, nil
}

func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		fmt.Printf(`{"level":"info","message":"request","method":%q,"path":%q,"duration_ms":%d}`+"\n",
			r.Method, r.URL.Path, time.Since(started).Milliseconds())
	})
}

func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				writeError(w, http.StatusInternalServerError, "internal_error", "unexpected server error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
