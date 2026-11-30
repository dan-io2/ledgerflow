//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type opsSession struct {
	client *http.Client
	csrf   string
	base   string
}

func loginOps(t *testing.T, email, password string) opsSession {
	t.Helper()
	base := os.Getenv("API_URL")
	client := &http.Client{Timeout: 10 * time.Second}
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	request, _ := http.NewRequest(http.MethodPost, base+"/api/v1/auth/login", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login status=%d", response.StatusCode)
	}
	var result struct {
		User struct {
			CSRF string `json:"csrf_token"`
		} `json:"user"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	client.Jar = newMemoryJar(response.Cookies())
	return opsSession{client: client, csrf: result.User.CSRF, base: base}
}

type memoryJar struct{ cookies []*http.Cookie }

func newMemoryJar(cookies []*http.Cookie) *memoryJar               { return &memoryJar{cookies: cookies} }
func (j *memoryJar) SetCookies(_ *url.URL, cookies []*http.Cookie) { j.cookies = cookies }
func (j *memoryJar) Cookies(_ *url.URL) []*http.Cookie             { return j.cookies }

func (s opsSession) request(t *testing.T, method, path string, body []byte, contentType string) (*http.Response, map[string]any) {
	t.Helper()
	request, _ := http.NewRequest(method, s.base+path, bytes.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if method != http.MethodGet {
		request.Header.Set("X-CSRF-Token", s.csrf)
	}
	response, err := s.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result map[string]any
	if response.StatusCode != http.StatusNoContent {
		_ = json.NewDecoder(response.Body).Decode(&result)
	}
	return response, result
}

func uploadCSV(t *testing.T, session opsSession, filename, csv string) map[string]any {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(csv))
	_ = writer.Close()
	response, result := session.request(t, http.MethodPost, "/api/v1/ops/settlements", body.Bytes(), writer.FormDataContentType())
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("upload status=%d body=%v", response.StatusCode, result)
	}
	return result
}

func TestPhase4OperationsWorkflow(t *testing.T) {
	if os.Getenv("API_URL") == "" {
		t.Skip("API_URL not configured")
	}
	badBody := bytes.NewBufferString(`{"email":"operator@ledgerflow.test","password":"wrong"}`)
	bad, err := http.Post(os.Getenv("API_URL")+"/api/v1/auth/login", "application/json", badBody)
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login=%d", bad.StatusCode)
	}
	unauthorized, err := http.Get(os.Getenv("API_URL") + "/api/v1/ops/summary")
	if err != nil {
		t.Fatal(err)
	}
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized summary=%d", unauthorized.StatusCode)
	}

	session := loginOps(t, "operator@ledgerflow.test", "ledgerflow-demo-operator")
	if response, _ := session.request(t, http.MethodGet, "/api/v1/ops/summary", nil, ""); response.StatusCode != http.StatusOK {
		t.Fatalf("summary=%d", response.StatusCode)
	}

	key := fmt.Sprintf("phase4-integration-%d", time.Now().UnixNano())
	createBody := fmt.Sprintf(`{"customer_id":"00000000-0000-4000-8000-000000000001","product_id":"10000000-0000-4000-8000-000000000001","type":"game_purchase","amount_minor":5999,"currency":"USD"}`)
	request, _ := http.NewRequest(http.MethodPost, session.base+"/api/v1/transactions", strings.NewReader(createBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	created, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var transaction map[string]any
	_ = json.NewDecoder(created.Body).Decode(&transaction)
	created.Body.Close()
	if created.StatusCode != http.StatusCreated {
		t.Fatalf("create=%d", created.StatusCode)
	}
	transactionID := transaction["id"].(string)
	deadline := time.Now().Add(15 * time.Second)
	for {
		response, detail := session.request(t, http.MethodGet, "/api/v1/ops/transactions/"+transactionID, nil, "")
		if response.StatusCode == http.StatusOK {
			if item, ok := detail["transaction"].(map[string]any); ok && item["status"] == "completed" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("transaction did not complete")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if response, result := session.request(t, http.MethodGet, "/api/v1/ops/transactions?search="+transactionID+"&limit=10", nil, ""); response.StatusCode != http.StatusOK || result["total"].(float64) < 1 {
		t.Fatalf("filtered transactions status=%d body=%v", response.StatusCode, result)
	}

	header := "settlement_id,transaction_id,transaction_type,amount_minor,currency,settlement_date,provider_reference\n"
	today := time.Now().UTC().Format("2006-01-02")
	csv := fmt.Sprintf("%sops-mismatch,%s,game_purchase,6000,USD,%s,ops-ref-%d\n", header, transactionID, today, time.Now().UnixNano())
	first := uploadCSV(t, session, "mismatch.csv", csv)
	second := uploadCSV(t, session, "renamed.csv", csv)
	if first["batch_id"] != second["batch_id"] || second["duplicate_file"] != true {
		t.Fatalf("duplicate upload mismatch first=%v second=%v", first, second)
	}
	reconcileBody, _ := json.Marshal(map[string]any{"batch_id": first["batch_id"], "cutoff_date": today})
	response, run := session.request(t, http.MethodPost, "/api/v1/ops/reconciliations", reconcileBody, "application/json")
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("reconcile=%d body=%v", response.StatusCode, run)
	}
	runID := run["run_id"].(string)
	response, results := session.request(t, http.MethodGet, "/api/v1/ops/reconciliations/"+runID+"/results?classification=AMOUNT_MISMATCH", nil, "")
	if response.StatusCode != http.StatusOK || results["total"].(float64) != 1 {
		t.Fatalf("results=%d body=%v", response.StatusCode, results)
	}
	resultID := results["items"].([]any)[0].(map[string]any)["id"].(string)
	createInvestigation, _ := json.Marshal(map[string]string{"reconciliation_result_id": resultID, "note": "Integration review note"})
	response, investigation := session.request(t, http.MethodPost, "/api/v1/ops/investigations", createInvestigation, "application/json")
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("investigation=%d body=%v", response.StatusCode, investigation)
	}
	investigationID := investigation["id"].(string)
	update, _ := json.Marshal(map[string]string{"status": "in_review", "note": "Second append-only note"})
	response, _ = session.request(t, http.MethodPatch, "/api/v1/ops/investigations/"+investigationID, update, "application/json")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("update=%d", response.StatusCode)
	}
	response, detail := session.request(t, http.MethodGet, "/api/v1/ops/investigations/"+investigationID, nil, "")
	if response.StatusCode != http.StatusOK || len(detail["notes"].([]any)) != 2 {
		t.Fatalf("investigation detail=%d body=%v", response.StatusCode, detail)
	}

	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var auditedActions int
	if err = pool.QueryRow(context.Background(), `SELECT count(DISTINCT action) FROM audit_logs WHERE actor_type='operations_user' AND entity_id IN ($1,$2,$3)`, first["batch_id"], runID, investigationID).Scan(&auditedActions); err != nil {
		t.Fatal(err)
	}
	if auditedActions != 4 {
		t.Fatalf("privileged operations were not fully audited: got %d actions", auditedActions)
	}
	var postings, entries int
	var debit, credit int64
	if err = pool.QueryRow(context.Background(), `SELECT count(DISTINCT lp.id),count(le.id),COALESCE(sum(le.amount_minor) FILTER (WHERE le.side='debit'),0),COALESCE(sum(le.amount_minor) FILTER (WHERE le.side='credit'),0) FROM ledger_postings lp JOIN ledger_entries le ON le.posting_id=lp.id WHERE lp.transaction_id=$1`, transactionID).Scan(&postings, &entries, &debit, &credit); err != nil {
		t.Fatal(err)
	}
	if postings != 1 || entries != 2 || debit != 5999 || credit != 5999 {
		t.Fatalf("ledger changed: %d %d %d %d", postings, entries, debit, credit)
	}

	hash, _ := bcrypt.GenerateFromPassword([]byte("read-only-password"), bcrypt.MinCost)
	email := fmt.Sprintf("reader-%d@ledgerflow.test", time.Now().UnixNano())
	_, err = pool.Exec(context.Background(), "INSERT INTO operations_users(email,display_name,password_hash,role) VALUES ($1,'Read Only',$2,'read_only')", email, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	reader := loginOps(t, email, "read-only-password")
	response, _ = reader.request(t, http.MethodPost, "/api/v1/ops/reconciliations", reconcileBody, "application/json")
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("reader mutation=%d", response.StatusCode)
	}
}
