package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/example/ledgerflow/internal/domain"
	transactionservice "github.com/example/ledgerflow/internal/transaction"
)

type failingRepository struct{ err error }

func (r *failingRepository) Create(context.Context, domain.Transaction) (domain.Transaction, bool, error) {
	return domain.Transaction{}, false, r.err
}
func (r *failingRepository) CreateRefund(context.Context, domain.Transaction) (domain.Transaction, bool, error) {
	return domain.Transaction{}, false, r.err
}
func (r *failingRepository) GetByID(context.Context, string) (domain.Transaction, error) {
	return domain.Transaction{}, r.err
}
func (r *failingRepository) List(context.Context, domain.ListFilter) (domain.TransactionPage, error) {
	return domain.TransactionPage{}, r.err
}
func (r *failingRepository) Ping(context.Context) error { return r.err }

type stubRepository struct{ item *domain.Transaction }

func (r *stubRepository) Create(_ context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	if r.item != nil {
		return *r.item, false, nil
	}
	r.item = &item
	return item, true, nil
}
func (r *stubRepository) CreateRefund(_ context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	if r.item != nil {
		return *r.item, false, nil
	}
	r.item = &item
	return item, true, nil
}
func (r *stubRepository) GetByID(_ context.Context, id string) (domain.Transaction, error) {
	if r.item == nil || r.item.ID != id {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return *r.item, nil
}
func (r *stubRepository) List(_ context.Context, filter domain.ListFilter) (domain.TransactionPage, error) {
	items := []domain.Transaction{}
	if r.item != nil {
		items = append(items, *r.item)
	}
	return domain.TransactionPage{Items: items, Limit: filter.Limit, Offset: filter.Offset, Total: len(items)}, nil
}
func (r *stubRepository) Ping(context.Context) error { return nil }

func TestCreateTransactionResponse(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	body := []byte(`{"customer_id":"00000000-0000-4000-8000-000000000001","product_id":"10000000-0000-4000-8000-000000000001","type":"game_purchase","amount_minor":6999,"currency":"USD"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewReader(body))
	request.Header.Set("Idempotency-Key", "checkout-123")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != "application/json" {
		t.Errorf("content type = %q", response.Header().Get("Content-Type"))
	}
	var item domain.Transaction
	if err := json.NewDecoder(response.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.AmountMinor != 6999 || item.ID == "" {
		t.Fatalf("unexpected response: %+v", item)
	}
}

func TestCreateTransactionValidationError(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewBufferString(`{"type":"game_purchase","amount_minor":-1,"currency":"USD"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestUnknownJSONFieldIsRejected(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewBufferString(`{"unknown":true}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestHealth(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestCreateRefundResponse(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/refunds", bytes.NewBufferString(`{"original_transaction_id":"purchase-1","amount_minor":2500,"currency":"usd"}`))
	request.Header.Set("Idempotency-Key", "refund-1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var item domain.Transaction
	if err := json.NewDecoder(response.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.Type != "refund" || item.AmountMinor != 2500 || item.Currency != "USD" {
		t.Fatalf("item=%+v", item)
	}
}

func TestRefundErrorResponses(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"missing", domain.ErrNotFound, http.StatusNotFound},
		{"not completed", domain.ErrOriginalNotCompleted, http.StatusConflict},
		{"exceeds", domain.ErrRefundExceedsAmount, http.StatusConflict},
		{"currency", domain.ErrCurrencyMismatch, http.StatusUnprocessableEntity},
		{"database", errors.New("database unavailable"), http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewHandler(transactionservice.NewService(&failingRepository{err: test.err}))
			request := httptest.NewRequest(http.MethodPost, "/api/v1/refunds", bytes.NewBufferString(`{"original_transaction_id":"purchase-1","amount_minor":1,"currency":"USD"}`))
			request.Header.Set("Idempotency-Key", "refund")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
	handler := NewHandler(transactionservice.NewService(&stubRepository{}))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/refunds", bytes.NewBufferString(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("validation status=%d", response.Code)
	}
}

func TestGetAndListTransactions(t *testing.T) {
	repository := &stubRepository{}
	handler := NewHandler(transactionservice.NewService(repository))
	body := []byte(`{"customer_id":"customer","type":"game_purchase","amount_minor":1,"currency":"USD"}`)
	create := httptest.NewRequest(http.MethodPost, "/api/v1/transactions", bytes.NewReader(body))
	create.Header.Set("Idempotency-Key", "key")
	createdResponse := httptest.NewRecorder()
	handler.ServeHTTP(createdResponse, create)
	var created domain.Transaction
	_ = json.NewDecoder(createdResponse.Body).Decode(&created)
	for _, path := range []string{"/api/v1/transactions/" + created.ID, "/api/v1/transactions?status=pending&limit=10&offset=0"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Errorf("GET %s status=%d", path, response.Code)
		}
	}
	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/transactions/missing", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status=%d", missing.Code)
	}
	for _, path := range []string{"/api/v1/transactions?limit=nope", "/api/v1/transactions?offset=nope"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("GET %s status=%d", path, response.Code)
		}
	}
	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, "/api/v1/transactions?status=unknown", nil))
	if invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid status=%d", invalid.Code)
	}
}

func TestRepositoryFailuresReturnServerErrors(t *testing.T) {
	handler := NewHandler(transactionservice.NewService(&failingRepository{err: errors.New("database unavailable")}))
	tests := []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/v1/transactions/id", nil),
		httptest.NewRequest(http.MethodGet, "/api/v1/transactions", nil),
		httptest.NewRequest(http.MethodGet, "/api/v1/health", nil),
	}
	for _, request := range tests {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		want := http.StatusInternalServerError
		if request.URL.Path == "/api/v1/health" {
			want = http.StatusServiceUnavailable
		}
		if response.Code != want {
			t.Errorf("%s status=%d want=%d", request.URL.Path, response.Code, want)
		}
	}
}
