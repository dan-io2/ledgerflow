package operations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPageParams(t *testing.T) {
	tests := []struct {
		query      string
		limit, off int
		wantErr    bool
	}{{"", 25, 0, false}, {"?limit=100&offset=12", 100, 12, false}, {"?limit=0", 0, 0, true}, {"?limit=101", 0, 0, true}, {"?offset=-1", 0, 0, true}, {"?limit=nope", 0, 0, true}}
	for _, test := range tests {
		r := httptest.NewRequest(http.MethodGet, "/ops"+test.query, nil)
		limit, offset, err := pageParams(r)
		if (err != nil) != test.wantErr || (!test.wantErr && (limit != test.limit || offset != test.off)) {
			t.Fatalf("query %q: got (%d,%d,%v)", test.query, limit, offset, err)
		}
	}
}

func TestDecodeJSONRejectsUnknownTrailingAndOversizedBodies(t *testing.T) {
	tests := []string{`{"known":"ok","extra":true}`, `{"known":"ok"}{"known":"again"}`, `{"known":"` + strings.Repeat("x", 128) + `"}`}
	for _, body := range tests {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		response := httptest.NewRecorder()
		var destination struct {
			Known string `json:"known"`
		}
		if err := decodeJSON(response, request, &destination, 64); err == nil {
			t.Fatalf("expected body to be rejected: %.40q", body)
		}
	}
}

func TestReconciliationClientUsesPrivateContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Service-Token") != "service-secret" {
			t.Fatal("service token missing")
		}
		switch r.URL.Path {
		case "/internal/v1/settlements":
			if r.Header.Get("X-Filename") != "safe.csv" || r.Header.Get("Content-Type") != "text/csv" {
				t.Fatal("invalid upload headers")
			}
			_, _ = w.Write([]byte(`{"batch_id":"batch-1"}`))
		case "/internal/v1/reconciliations":
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input["batch_id"] != "batch-1" || input["cutoff_date"] != "2026-10-29" {
				t.Fatalf("invalid reconciliation body: %#v, %v", input, err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"run_id":"run-1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewReconciliationClient(server.URL+"/", "service-secret")
	var batch map[string]string
	if err := client.Ingest(context.Background(), "safe.csv", []byte("header\n"), &batch); err != nil || batch["batch_id"] != "batch-1" {
		t.Fatalf("ingest: %#v, %v", batch, err)
	}
	var run map[string]string
	if err := client.Reconcile(context.Background(), "batch-1", "2026-10-29", &run); err != nil || run["run_id"] != "run-1" {
		t.Fatalf("reconcile: %#v, %v", run, err)
	}
}

func TestReconciliationClientReportsServiceFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "invalid settlement", http.StatusUnprocessableEntity)
	}))
	defer server.Close()
	client := NewReconciliationClient(server.URL, "token")
	var result any
	err := client.Ingest(context.Background(), "batch.csv", []byte("bad"), &result)
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "invalid settlement") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSessionCookieSecurityAttributesAndTokens(t *testing.T) {
	token, err := randomToken()
	if err != nil || len(token) != 64 || hashToken(token) == token {
		t.Fatalf("unexpected token: %q, %v", token, err)
	}
	response := httptest.NewRecorder()
	setSessionCookie(response, token, true, time.Now().Add(time.Hour))
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("insecure session cookie: %#v", cookies)
	}
}
