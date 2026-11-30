package operations

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const maxSettlementBytes = 10 * 1024 * 1024

type Handler struct {
	pool         *pgxpool.Pool
	reconcile    *ReconciliationClient
	secureCookie bool
}

func NewHandler(pool *pgxpool.Pool, reconcile *ReconciliationClient, secureCookie bool) http.Handler {
	h := &Handler{pool: pool, reconcile: reconcile, secureCookie: secureCookie}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/logout", h.requireAuth(false, h.logout))
	mux.HandleFunc("GET /api/v1/auth/me", h.requireAuth(false, h.me))
	mux.HandleFunc("GET /api/v1/ops/summary", h.requireAuth(false, h.summary))
	mux.HandleFunc("GET /api/v1/ops/monitoring", h.requireAuth(false, h.monitoring))
	mux.HandleFunc("GET /api/v1/ops/transactions", h.requireAuth(false, h.transactions))
	mux.HandleFunc("GET /api/v1/ops/transactions/{id}", h.requireAuth(false, h.transactionDetail))
	mux.HandleFunc("GET /api/v1/ops/ledger/postings/{id}", h.requireAuth(false, h.postingDetail))
	mux.HandleFunc("GET /api/v1/ops/settlements", h.requireAuth(false, h.settlementBatches))
	mux.HandleFunc("POST /api/v1/ops/settlements", h.requireAuth(true, h.uploadSettlement))
	mux.HandleFunc("GET /api/v1/ops/reconciliations", h.requireAuth(false, h.reconciliationRuns))
	mux.HandleFunc("POST /api/v1/ops/reconciliations", h.requireAuth(true, h.executeReconciliation))
	mux.HandleFunc("GET /api/v1/ops/reconciliations/{id}/results", h.requireAuth(false, h.reconciliationResults))
	mux.HandleFunc("GET /api/v1/ops/investigations", h.requireAuth(false, h.investigations))
	mux.HandleFunc("POST /api/v1/ops/investigations", h.requireAuth(true, h.createInvestigation))
	mux.HandleFunc("GET /api/v1/ops/investigations/{id}", h.requireAuth(false, h.investigationDetail))
	mux.HandleFunc("PATCH /api/v1/ops/investigations/{id}", h.requireAuth(true, h.updateInvestigation))
	return mux
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var input struct{ Email, Password string }
	if err := decodeJSON(w, r, &input, 8<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var user User
	var passwordHash string
	err := h.pool.QueryRow(r.Context(), `SELECT id::text,email,display_name,role,password_hash FROM operations_users
		WHERE lower(email)=lower($1) AND active`, strings.TrimSpace(input.Email)).Scan(
		&user.ID, &user.Email, &user.DisplayName, &user.Role, &passwordHash)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(input.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "email or password is incorrect")
		return
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to create session")
		return
	}
	csrf, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to create session")
		return
	}
	expires := time.Now().UTC().Add(8 * time.Hour)
	_, err = h.pool.Exec(r.Context(), `INSERT INTO operations_sessions(user_id,token_hash,csrf_hash,expires_at)
		VALUES ($1,$2,$3,$4)`, user.ID, hashToken(token), hashToken(csrf), expires)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "unable to create session")
		return
	}
	user.CSRFToken = csrf
	setSessionCookie(w, token, h.secureCookie, expires)
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "expires_at": expires})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request, _ User) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		_, _ = h.pool.Exec(r.Context(), "DELETE FROM operations_sessions WHERE token_hash=$1", hashToken(cookie.Value))
	}
	setSessionCookie(w, "", h.secureCookie, time.Unix(1, 0))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, _ *http.Request, user User) {
	writeJSON(w, http.StatusOK, user)
}

func (h *Handler) summary(w http.ResponseWriter, r *http.Request, _ User) {
	const query = `SELECT jsonb_build_object(
		'total_processed',count(*) FILTER (WHERE status='completed'),
		'transaction_value_minor',COALESCE(sum(amount_minor) FILTER (WHERE status='completed' AND type<>'refund'),0),
		'refund_value_minor',COALESCE(sum(amount_minor) FILTER (WHERE status='completed' AND type='refund'),0),
		'processing_success_rate',CASE WHEN count(*)=0 THEN 0 ELSE round(100.0*count(*) FILTER (WHERE status='completed')/count(*),1) END,
		'unresolved_discrepancies',(SELECT count(*) FROM reconciliation_results rr LEFT JOIN investigations i ON i.reconciliation_result_id=rr.id WHERE rr.classification<>'MATCHED' AND COALESCE(i.status,'open')<>'resolved'),
		'recent_transactions',(SELECT COALESCE(jsonb_agg(to_jsonb(x)),'[]'::jsonb) FROM (SELECT id::text,type::text,status::text,amount_minor,currency,created_at FROM transactions ORDER BY created_at DESC LIMIT 8) x),
		'trends',(SELECT COALESCE(jsonb_agg(jsonb_build_object('day',d.trend_date,'transactions',d.transactions,'revenue_minor',d.revenue_minor) ORDER BY d.trend_date),'[]'::jsonb) FROM (SELECT created_at::date trend_date,count(*) transactions,COALESCE(sum(amount_minor) FILTER (WHERE type<>'refund'),0) revenue_minor FROM transactions WHERE created_at>=current_date-interval '13 days' GROUP BY created_at::date) d)
	) FROM transactions`
	h.writeQueryJSON(w, r, query)
}

func (h *Handler) monitoring(w http.ResponseWriter, r *http.Request, _ User) {
	const query = `SELECT jsonb_build_object(
		'throughput_24h',(SELECT count(*) FROM transactions WHERE created_at>=now()-interval '24 hours'),
		'processing_failures',(SELECT count(*) FROM transaction_events WHERE status='failed'),
		'pending_outbox',(SELECT count(*) FROM outbox_events WHERE published_at IS NULL),
		'dead_letters',(SELECT count(*) FROM dead_letter_events),
		'services',jsonb_build_object('api','healthy','postgres','healthy','redpanda',null,'reconciliation',null)
	)`
	h.writeQueryJSON(w, r, query)
}

func pageParams(r *http.Request) (int, int, error) {
	limit, offset := 25, 0
	var err error
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
	}
	if err == nil {
		if value := r.URL.Query().Get("offset"); value != "" {
			offset, err = strconv.Atoi(value)
		}
	}
	if err != nil || limit < 1 || limit > 100 || offset < 0 {
		return 0, 0, errors.New("limit must be 1–100 and offset must be non-negative")
	}
	return limit, offset, nil
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request, _ User) {
	limit, offset, err := pageParams(r)
	if err != nil {
		writeError(w, 400, "invalid_query", err.Error())
		return
	}
	status, kind, search := r.URL.Query().Get("status"), r.URL.Query().Get("type"), strings.TrimSpace(r.URL.Query().Get("search"))
	const query = `WITH filtered AS (SELECT id,type,status,amount_minor,currency,customer_id,original_transaction_id,created_at,updated_at FROM transactions
		WHERE ($1='' OR status::text=$1) AND ($2='' OR type::text=$2) AND ($3='' OR id::text ILIKE '%'||$3||'%' OR idempotency_key ILIKE '%'||$3||'%'))
		SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id::text,type::text,status::text,amount_minor,currency,customer_id::text,original_transaction_id::text,created_at,updated_at FROM filtered ORDER BY created_at DESC LIMIT $4 OFFSET $5) x),'[]'::jsonb),'total',(SELECT count(*) FROM filtered),'limit',$4,'offset',$5)`
	h.writeQueryJSON(w, r, query, status, kind, search, limit, offset)
}

func (h *Handler) transactionDetail(w http.ResponseWriter, r *http.Request, _ User) {
	const query = `SELECT jsonb_build_object('transaction',to_jsonb(t),'events',COALESCE((SELECT jsonb_agg(to_jsonb(e) ORDER BY e.created_at) FROM (SELECT id::text,event_id::text,event_type,status::text,attempt_count,error_message,created_at,processed_at FROM transaction_events WHERE transaction_id=t.raw_id) e),'[]'::jsonb),'posting',(SELECT jsonb_build_object('id',lp.id::text,'description',lp.description,'posted_at',lp.posted_at,'currency',lp.currency,'debit_total_minor',lp.debit_total_minor,'credit_total_minor',lp.credit_total_minor,'entries',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',le.id::text,'account_code',la.code,'account_name',la.name,'side',le.side,'amount_minor',le.amount_minor,'currency',le.currency) ORDER BY le.side) FROM ledger_entries le JOIN ledger_accounts la ON la.id=le.account_id WHERE le.posting_id=lp.id),'[]'::jsonb)) FROM ledger_postings lp WHERE lp.transaction_id=t.raw_id)) FROM (SELECT id raw_id,id::text id,type::text type,status::text status,amount_minor,currency,customer_id::text,product_id::text,original_transaction_id::text,created_at,updated_at FROM transactions WHERE id=$1) t`
	h.writeQueryJSONNotFound(w, r, query, r.PathValue("id"))
}

func (h *Handler) postingDetail(w http.ResponseWriter, r *http.Request, _ User) {
	const query = `SELECT jsonb_build_object('id',lp.id::text,'transaction_id',lp.transaction_id::text,'posted_at',lp.posted_at,'description',lp.description,'currency',lp.currency,'debit_total_minor',lp.debit_total_minor,'credit_total_minor',lp.credit_total_minor,'entries',COALESCE(jsonb_agg(jsonb_build_object('id',le.id::text,'account_code',la.code,'account_name',la.name,'side',le.side,'amount_minor',le.amount_minor,'currency',le.currency) ORDER BY le.side),'[]'::jsonb)) FROM ledger_postings lp JOIN ledger_entries le ON le.posting_id=lp.id JOIN ledger_accounts la ON la.id=le.account_id WHERE lp.id=$1 GROUP BY lp.id`
	h.writeQueryJSONNotFound(w, r, query, r.PathValue("id"))
}

func (h *Handler) settlementBatches(w http.ResponseWriter, r *http.Request, _ User) {
	limit, offset, err := pageParams(r)
	if err != nil {
		writeError(w, 400, "invalid_query", err.Error())
		return
	}
	const query = `SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id::text,file_name,file_sha256,status,record_count,error_count,file_size_bytes,imported_at,completed_at FROM settlement_batches ORDER BY imported_at DESC LIMIT $1 OFFSET $2) x),'[]'::jsonb),'total',(SELECT count(*) FROM settlement_batches),'limit',$1,'offset',$2)`
	h.writeQueryJSON(w, r, query, limit, offset)
}

func (h *Handler) uploadSettlement(w http.ResponseWriter, r *http.Request, user User) {
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, "invalid_upload", "multipart CSV file is required")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		writeError(w, 400, "invalid_upload", "file field is required")
		return
	}
	filename := filepath.Base(part.FileName())
	if strings.ToLower(filepath.Ext(filename)) != ".csv" {
		writeError(w, 415, "unsupported_media_type", "only CSV files are supported")
		return
	}
	data, err := io.ReadAll(io.LimitReader(part, maxSettlementBytes+1))
	if err != nil {
		writeError(w, 400, "invalid_upload", "unable to read upload")
		return
	}
	if len(data) > maxSettlementBytes {
		writeError(w, 413, "file_too_large", "settlement file exceeds 10 MiB")
		return
	}
	var result map[string]any
	if err := h.reconcile.Ingest(r.Context(), filename, data, &result); err != nil {
		writeError(w, 422, "ingestion_failed", err.Error())
		return
	}
	batchID, _ := result["batch_id"].(string)
	h.audit(r, user, "settlement.upload", "settlement_batch", batchID, result)
	writeJSON(w, http.StatusCreated, result)
}

func (h *Handler) reconciliationRuns(w http.ResponseWriter, r *http.Request, _ User) {
	limit, offset, err := pageParams(r)
	if err != nil {
		writeError(w, 400, "invalid_query", err.Error())
		return
	}
	const query = `SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT rr.id::text,rr.batch_id::text,sb.file_name,rr.cutoff_date,rr.status,rr.started_at,rr.completed_at,rr.summary FROM reconciliation_runs rr JOIN settlement_batches sb ON sb.id=rr.batch_id ORDER BY rr.started_at DESC LIMIT $1 OFFSET $2) x),'[]'::jsonb),'total',(SELECT count(*) FROM reconciliation_runs),'limit',$1,'offset',$2)`
	h.writeQueryJSON(w, r, query, limit, offset)
}

func (h *Handler) executeReconciliation(w http.ResponseWriter, r *http.Request, user User) {
	var input struct {
		BatchID    string `json:"batch_id"`
		CutoffDate string `json:"cutoff_date"`
	}
	if err := decodeJSON(w, r, &input, 16<<10); err != nil || input.BatchID == "" || input.CutoffDate == "" {
		writeError(w, 400, "invalid_request", "batch_id and cutoff_date are required")
		return
	}
	if _, err := time.Parse("2006-01-02", input.CutoffDate); err != nil {
		writeError(w, 422, "invalid_cutoff", "cutoff_date must be YYYY-MM-DD")
		return
	}
	var result map[string]any
	if err := h.reconcile.Reconcile(r.Context(), input.BatchID, input.CutoffDate, &result); err != nil {
		writeError(w, 422, "reconciliation_failed", err.Error())
		return
	}
	runID, _ := result["run_id"].(string)
	h.audit(r, user, "reconciliation.execute", "reconciliation_run", runID, result)
	writeJSON(w, http.StatusCreated, result)
}

func (h *Handler) reconciliationResults(w http.ResponseWriter, r *http.Request, _ User) {
	limit, offset, err := pageParams(r)
	if err != nil {
		writeError(w, 400, "invalid_query", err.Error())
		return
	}
	classification := r.URL.Query().Get("classification")
	const query = `WITH filtered AS (SELECT rr.*,COALESCE(i.status,'uninvestigated') investigation_status,i.id investigation_id FROM reconciliation_results rr LEFT JOIN investigations i ON i.reconciliation_result_id=rr.id WHERE rr.run_id=$1 AND ($2='' OR rr.classification=$2)) SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id::text,transaction_id::text,classification,internal_amount_minor,settlement_amount_minor,internal_currency,settlement_currency,discrepancy_minor,details,investigation_status,investigation_id::text,created_at FROM filtered ORDER BY created_at,id LIMIT $3 OFFSET $4) x),'[]'::jsonb),'total',(SELECT count(*) FROM filtered),'limit',$3,'offset',$4)`
	h.writeQueryJSON(w, r, query, r.PathValue("id"), classification, limit, offset)
}

func (h *Handler) investigations(w http.ResponseWriter, r *http.Request, _ User) {
	limit, offset, err := pageParams(r)
	if err != nil {
		writeError(w, 400, "invalid_query", err.Error())
		return
	}
	status := r.URL.Query().Get("status")
	const query = `WITH filtered AS (SELECT i.id,i.status,i.created_at,i.updated_at,i.resolved_at,rr.id result_id,rr.run_id,rr.transaction_id,rr.classification,rr.discrepancy_minor FROM investigations i JOIN reconciliation_results rr ON rr.id=i.reconciliation_result_id WHERE ($1='' OR i.status=$1)) SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id::text,status,result_id::text,run_id::text,transaction_id::text,classification,discrepancy_minor,created_at,updated_at,resolved_at FROM filtered ORDER BY updated_at DESC LIMIT $2 OFFSET $3) x),'[]'::jsonb),'total',(SELECT count(*) FROM filtered),'limit',$2,'offset',$3)`
	h.writeQueryJSON(w, r, query, status, limit, offset)
}

func (h *Handler) createInvestigation(w http.ResponseWriter, r *http.Request, user User) {
	var input struct {
		ResultID string `json:"reconciliation_result_id"`
		Note     string `json:"note"`
	}
	if err := decodeJSON(w, r, &input, 8<<10); err != nil || strings.TrimSpace(input.Note) == "" {
		writeError(w, 400, "invalid_request", "reconciliation_result_id and note are required")
		return
	}
	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "internal_error", "unable to create investigation")
		return
	}
	defer tx.Rollback(r.Context())
	var id string
	err = tx.QueryRow(r.Context(), `INSERT INTO investigations(reconciliation_result_id,status,created_by) SELECT $1,'open',$2 FROM reconciliation_results WHERE id=$1 AND classification<>'MATCHED' ON CONFLICT (reconciliation_result_id) DO UPDATE SET updated_at=now() RETURNING id::text`, input.ResultID, user.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 422, "invalid_result", "result is missing or matched")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "unable to create investigation")
		return
	}
	if _, err = tx.Exec(r.Context(), "INSERT INTO investigation_notes(investigation_id,author_id,note) VALUES ($1,$2,$3)", id, user.ID, strings.TrimSpace(input.Note)); err != nil {
		writeError(w, 422, "invalid_note", "note must contain 1–4000 characters")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "internal_error", "unable to create investigation")
		return
	}
	h.audit(r, user, "investigation.create", "investigation", id, map[string]string{"note": "[recorded]"})
	writeJSON(w, 201, map[string]string{"id": id, "status": "open"})
}

func (h *Handler) investigationDetail(w http.ResponseWriter, r *http.Request, _ User) {
	const query = `SELECT jsonb_build_object('id',i.id::text,'status',i.status,'reconciliation_result_id',i.reconciliation_result_id::text,'classification',rr.classification,'transaction_id',rr.transaction_id::text,'discrepancy_minor',rr.discrepancy_minor,'created_at',i.created_at,'updated_at',i.updated_at,'resolved_at',i.resolved_at,'notes',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',n.id::text,'note',n.note,'created_at',n.created_at,'author',u.display_name) ORDER BY n.created_at,n.id) FROM investigation_notes n JOIN operations_users u ON u.id=n.author_id WHERE n.investigation_id=i.id),'[]'::jsonb)) FROM investigations i JOIN reconciliation_results rr ON rr.id=i.reconciliation_result_id WHERE i.id=$1`
	h.writeQueryJSONNotFound(w, r, query, r.PathValue("id"))
}

func (h *Handler) updateInvestigation(w http.ResponseWriter, r *http.Request, user User) {
	var input struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(w, r, &input, 8<<10); err != nil || (input.Status == "" && strings.TrimSpace(input.Note) == "") {
		writeError(w, 400, "invalid_request", "status or note is required")
		return
	}
	if input.Status != "" && input.Status != "open" && input.Status != "in_review" && input.Status != "resolved" {
		writeError(w, 422, "invalid_status", "status must be open, in_review, or resolved")
		return
	}
	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "internal_error", "unable to update investigation")
		return
	}
	defer tx.Rollback(r.Context())
	var id string
	err = tx.QueryRow(r.Context(), `UPDATE investigations SET status=COALESCE(NULLIF($2,''),status),updated_at=now(),resolved_at=CASE WHEN $2='resolved' THEN now() WHEN $2<>'' THEN NULL ELSE resolved_at END WHERE id=$1 RETURNING id::text`, r.PathValue("id"), input.Status).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "not_found", "investigation not found")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "unable to update investigation")
		return
	}
	if note := strings.TrimSpace(input.Note); note != "" {
		if _, err = tx.Exec(r.Context(), "INSERT INTO investigation_notes(investigation_id,author_id,note) VALUES ($1,$2,$3)", id, user.ID, note); err != nil {
			writeError(w, 422, "invalid_note", "note must contain 1–4000 characters")
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "internal_error", "unable to update investigation")
		return
	}
	h.audit(r, user, "investigation.update", "investigation", id, map[string]string{"status": input.Status, "note": "[recorded]"})
	writeJSON(w, 200, map[string]string{"id": id, "status": input.Status})
}

func (h *Handler) writeQueryJSON(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	var raw []byte
	if err := h.pool.QueryRow(r.Context(), query, args...).Scan(&raw); err != nil {
		writeError(w, 500, "internal_error", "unable to load operations data")
		return
	}
	writeRawJSON(w, 200, raw)
}
func (h *Handler) writeQueryJSONNotFound(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	var raw []byte
	err := h.pool.QueryRow(r.Context(), query, args...).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "not_found", "record not found")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "unable to load operations data")
		return
	}
	writeRawJSON(w, 200, raw)
}
func (h *Handler) audit(r *http.Request, user User, action, entityType, entityID string, after any) {
	payload, _ := json.Marshal(after)
	_, _ = h.pool.Exec(r.Context(), `INSERT INTO audit_logs(actor_type,actor_id,action,entity_type,entity_id,after_data) VALUES ('operations_user',$1,$2,$3,$4,$5::jsonb)`, user.ID, action, entityType, entityID, string(payload))
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any, max int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return errors.New("invalid JSON body")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeRawJSON(w http.ResponseWriter, status int, value []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(value)
}
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
