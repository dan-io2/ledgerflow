package operations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ReconciliationClient struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewReconciliationClient(baseURL, token string) *ReconciliationClient {
	return &ReconciliationClient{baseURL: strings.TrimRight(baseURL, "/"), token: token, client: &http.Client{Timeout: 35 * time.Second}}
}

func (c *ReconciliationClient) request(ctx context.Context, method, path, filename string, body []byte, result any) error {
	if _, err := url.ParseRequestURI(c.baseURL + path); err != nil {
		return fmt.Errorf("invalid reconciliation service URL: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-Service-Token", c.token)
	if filename != "" {
		req.Header.Set("X-Filename", filename)
		req.Header.Set("Content-Type", "text/csv")
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("reconciliation service unavailable: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("reconciliation service returned %d: %s", response.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	return json.Unmarshal(responseBody, result)
}

func (c *ReconciliationClient) Ingest(ctx context.Context, filename string, data []byte, result any) error {
	return c.request(ctx, http.MethodPost, "/internal/v1/settlements", filename, data, result)
}

func (c *ReconciliationClient) Reconcile(ctx context.Context, batchID, cutoff string, result any) error {
	body, _ := json.Marshal(map[string]string{"batch_id": batchID, "cutoff_date": cutoff})
	return c.request(ctx, http.MethodPost, "/internal/v1/reconciliations", "", body, result)
}
