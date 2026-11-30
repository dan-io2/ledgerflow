//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/event"
	"github.com/example/ledgerflow/internal/id"
	"github.com/example/ledgerflow/internal/outbox"
	"github.com/example/ledgerflow/internal/processor"
	transactionrepo "github.com/example/ledgerflow/internal/transaction"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
)

const customerID = "00000000-0000-4000-8000-000000000001"

func TestPhase2PurchaseReplayAndRefund(t *testing.T) {
	if os.Getenv("DIRECT_STORE_TESTS") == "1" {
		t.Skip("direct store coverage mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	databaseURL := requiredEnv(t, "DATABASE_URL")
	apiURL := requiredEnv(t, "API_URL")
	brokerAddress := requiredEnv(t, "KAFKA_BROKERS")
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	purchaseKey := "integration-purchase-" + newID(t)
	purchase := postJSON(t, apiURL+"/api/v1/transactions", purchaseKey, map[string]any{
		"customer_id": customerID, "type": "game_purchase", "amount_minor": 5999, "currency": "USD",
	}, http.StatusCreated)
	waitForStatus(t, ctx, pool, purchase.ID, "completed")

	var eventID string
	var payload []byte
	var eventType string
	var aggregateID string
	var createdAt time.Time
	var publishedAt *time.Time
	err = pool.QueryRow(ctx, `SELECT id,payload,event_type,aggregate_id,created_at,published_at FROM outbox_events WHERE aggregate_id=$1`, purchase.ID).Scan(&eventID, &payload, &eventType, &aggregateID, &createdAt, &publishedAt)
	if err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("outbox event was processed but not marked published")
	}
	assertAuditAndBalancedPosting(t, ctx, pool, purchase.ID, "debit", "SETTLEMENT_RECEIVABLE_USD", 5999)

	data := json.RawMessage(payload)
	envelopeBytes, err := json.Marshal(event.Envelope{SpecVersion: event.SpecVersion, ID: eventID, Type: eventType, AggregateID: aggregateID, OccurredAt: createdAt, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	producer, err := kgo.NewClient(kgo.SeedBrokers(brokerAddress))
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	if err := producer.ProduceSync(ctx, &kgo.Record{Topic: "transactions.v1", Key: []byte(purchase.ID), Value: envelopeBytes}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	waitForQuery(t, ctx, pool, `SELECT count(*)=1 AND max(attempt_count)>=2 FROM transaction_events WHERE event_id=$1`, eventID)
	var postingCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ledger_postings WHERE transaction_id=$1`, purchase.ID).Scan(&postingCount); err != nil {
		t.Fatal(err)
	}
	if postingCount != 1 {
		t.Fatalf("replay created %d postings", postingCount)
	}

	refundKey := "integration-refund-" + newID(t)
	refund := postJSON(t, apiURL+"/api/v1/refunds", refundKey, map[string]any{
		"original_transaction_id": purchase.ID, "amount_minor": 2500, "currency": "USD",
	}, http.StatusCreated)
	waitForStatus(t, ctx, pool, refund.ID, "completed")
	assertAuditAndBalancedPosting(t, ctx, pool, refund.ID, "debit", "MARKETPLACE_REVENUE_USD", 2500)

	// Two 3000-minor-unit refunds race for only 3499 remaining. Locking the
	// original transaction must reserve one and reject the other.
	statuses := make(chan int, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			key := "integration-concurrent-refund-" + newID(t)
			statuses <- postJSONStatus(t, apiURL+"/api/v1/refunds", key, map[string]any{"original_transaction_id": purchase.ID, "amount_minor": 3000, "currency": "USD"})
		}()
	}
	wait.Wait()
	close(statuses)
	created, conflict := 0, 0
	for status := range statuses {
		if status == http.StatusCreated {
			created++
		}
		if status == http.StatusConflict {
			conflict++
		}
	}
	if created != 1 || conflict != 1 {
		t.Fatalf("concurrent refund statuses: created=%d conflict=%d", created, conflict)
	}
}

func TestDatabaseCriticalPaths(t *testing.T) {
	if os.Getenv("DIRECT_STORE_TESTS") != "1" {
		t.Skip("DIRECT_STORE_TESTS not enabled")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, requiredEnv(t, "DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository := transactionrepo.NewPostgresRepository(pool)
	now := time.Now().UTC()
	purchaseID := newID(t)
	purchase := domain.Transaction{ID: purchaseID, IdempotencyKey: "store-purchase-" + purchaseID, CustomerID: customerID, Type: "game_purchase", Status: "pending", AmountMinor: 5999, Currency: "USD", CreatedAt: now, UpdatedAt: now}
	created, wasCreated, err := repository.Create(ctx, purchase)
	if err != nil || !wasCreated {
		t.Fatalf("Create()=%+v,%v,%v", created, wasCreated, err)
	}
	replayed, wasCreated, err := repository.Create(ctx, purchase)
	if err != nil || wasCreated || replayed.ID != purchase.ID {
		t.Fatalf("replay=%+v,%v,%v", replayed, wasCreated, err)
	}
	var outboxCount, auditCount int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM outbox_events WHERE aggregate_id=$1),(SELECT count(*) FROM audit_logs WHERE entity_id=$1)`, purchase.ID).Scan(&outboxCount, &auditCount); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 1 || auditCount != 1 {
		t.Fatalf("atomic rows outbox=%d audit=%d", outboxCount, auditCount)
	}
	if loaded, err := repository.GetByID(ctx, purchase.ID); err != nil || loaded.ID != purchase.ID {
		t.Fatalf("GetByID()=%+v,%v", loaded, err)
	}
	if _, err := repository.GetByID(ctx, newID(t)); err == nil {
		t.Fatal("missing transaction found")
	}
	page, err := repository.List(ctx, domain.ListFilter{Status: "pending", Type: "game_purchase", Limit: 10})
	if err != nil || page.Total < 1 {
		t.Fatalf("List()=%+v,%v", page, err)
	}
	if err := repository.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	invalidID := newID(t)
	invalid := purchase
	invalid.ID, invalid.IdempotencyKey, invalid.CustomerID = invalidID, "invalid-customer-"+invalidID, newID(t)
	if _, _, err := repository.Create(ctx, invalid); err == nil {
		t.Fatal("invalid customer transaction committed")
	}
	var cleanRollback bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM outbox_events WHERE aggregate_id=$1)=0 AND (SELECT count(*) FROM audit_logs WHERE entity_id=$1)=0`, invalidID).Scan(&cleanRollback); err != nil || !cleanRollback {
		t.Fatalf("failed create left side effects: clean=%v err=%v", cleanRollback, err)
	}

	outboxStore := outbox.NewPostgresStore(pool)
	messages, err := outboxStore.Claim(ctx, "integration-worker", 1, time.Minute)
	if err != nil || len(messages) != 1 {
		t.Fatalf("Claim()=%+v,%v", messages, err)
	}
	message := messages[0]
	if err := outboxStore.MarkFailed(ctx, "integration-worker", message.ID, fmt.Errorf("simulated broker interruption")); err != nil {
		t.Fatal(err)
	}
	var publishedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT published_at FROM outbox_events WHERE id=$1`, message.ID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt != nil {
		t.Fatal("failed publication was marked published")
	}
	if _, err := pool.Exec(ctx, `UPDATE outbox_events SET next_attempt_at=now() WHERE id=$1`, message.ID); err != nil {
		t.Fatal(err)
	}
	messages, err = outboxStore.Claim(ctx, "integration-worker-2", 1, time.Minute)
	if err != nil || len(messages) != 1 {
		t.Fatalf("reclaim=%+v,%v", messages, err)
	}
	if err := outboxStore.MarkPublished(ctx, "integration-worker-2", message.ID); err != nil {
		t.Fatal(err)
	}

	envelope := loadEnvelope(t, ctx, pool, purchase.ID)
	processorStore := processor.NewPostgresStore(pool)
	result, err := processorStore.Process(ctx, envelope, purchase)
	if err != nil || result.Duplicate {
		t.Fatalf("Process()=%+v,%v", result, err)
	}
	result, err = processorStore.Process(ctx, envelope, purchase)
	if err != nil || !result.Duplicate {
		t.Fatalf("replay Process()=%+v,%v", result, err)
	}

	refundID := newID(t)
	originalID := purchase.ID
	refund := domain.Transaction{ID: refundID, IdempotencyKey: "store-refund-" + refundID, OriginalTransactionID: &originalID, Type: "refund", Status: "pending", AmountMinor: 2000, Currency: "USD", CreatedAt: now, UpdatedAt: now}
	refund, wasCreated, err = repository.CreateRefund(ctx, refund)
	if err != nil || !wasCreated {
		t.Fatalf("CreateRefund()=%+v,%v,%v", refund, wasCreated, err)
	}
	if replay, createdAgain, err := repository.CreateRefund(ctx, refund); err != nil || createdAgain || replay.ID != refund.ID {
		t.Fatalf("refund replay=%+v,%v,%v", replay, createdAgain, err)
	}
	refundEvent := loadEnvelope(t, ctx, pool, refund.ID)
	if result, err := processorStore.Process(ctx, refundEvent, refund); err != nil || result.Duplicate {
		t.Fatalf("refund Process()=%+v,%v", result, err)
	}

	excess := refund
	excess.ID = newID(t)
	excess.IdempotencyKey = "excess-" + excess.ID
	excess.AmountMinor = 5000
	if _, _, err := repository.CreateRefund(ctx, excess); err == nil {
		t.Fatal("excess refund accepted")
	}
	mismatch := excess
	mismatch.ID, mismatch.IdempotencyKey, mismatch.AmountMinor, mismatch.Currency = newID(t), "mismatch-"+newID(t), 1, "EUR"
	if _, _, err := repository.CreateRefund(ctx, mismatch); err == nil {
		t.Fatal("currency mismatch accepted")
	}
	missing := excess
	missingOriginal := newID(t)
	missing.ID, missing.IdempotencyKey, missing.OriginalTransactionID, missing.AmountMinor = newID(t), "missing-"+newID(t), &missingOriginal, 1
	if _, _, err := repository.CreateRefund(ctx, missing); err == nil {
		t.Fatal("missing original accepted")
	}

	failedID := newID(t)
	failed := purchase
	failed.ID = failedID
	failed.IdempotencyKey = "failed-" + failedID
	if _, _, err := repository.Create(ctx, failed); err != nil {
		t.Fatal(err)
	}
	notCompleted := excess
	notCompleted.ID, notCompleted.IdempotencyKey, notCompleted.OriginalTransactionID, notCompleted.AmountMinor = newID(t), "not-completed-"+newID(t), &failed.ID, 1
	if _, _, err := repository.CreateRefund(ctx, notCompleted); err == nil {
		t.Fatal("refund of pending transaction accepted")
	}
	failedEvent := loadEnvelope(t, ctx, pool, failed.ID)
	raw, _ := json.Marshal(failedEvent)
	if err := processorStore.RecordFailure(ctx, failedEvent, raw, fmt.Errorf("permanent test failure")); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, ctx, pool, failed.ID, "failed")
}

func loadEnvelope(t *testing.T, ctx context.Context, pool *pgxpool.Pool, transactionID string) event.Envelope {
	t.Helper()
	var envelope event.Envelope
	envelope.SpecVersion = event.SpecVersion
	if err := pool.QueryRow(ctx, `SELECT id,event_type,aggregate_id,created_at,payload FROM outbox_events WHERE aggregate_id=$1`, transactionID).Scan(&envelope.ID, &envelope.Type, &envelope.AggregateID, &envelope.OccurredAt, &envelope.Data); err != nil {
		t.Fatal(err)
	}
	return envelope
}

func assertAuditAndBalancedPosting(t *testing.T, ctx context.Context, pool *pgxpool.Pool, transactionID, debitSide, debitAccount string, amount int64) {
	t.Helper()
	var debits, credits int64
	var entries, audits int
	var actualAccount string
	err := pool.QueryRow(ctx, `SELECT p.debit_total_minor,p.credit_total_minor,count(e.id),
		max(a.code) FILTER(WHERE e.side=$2),
		(SELECT count(*) FROM audit_logs WHERE entity_id=$1)
		FROM ledger_postings p JOIN ledger_entries e ON e.posting_id=p.id JOIN ledger_accounts a ON a.id=e.account_id
		WHERE p.transaction_id=$1 GROUP BY p.id`, transactionID, debitSide).Scan(&debits, &credits, &entries, &actualAccount, &audits)
	if err != nil {
		t.Fatal(err)
	}
	if debits != amount || credits != amount || entries != 2 || actualAccount != debitAccount || audits < 2 {
		t.Fatalf("posting debit=%d credit=%d entries=%d account=%s audits=%d", debits, credits, entries, actualAccount, audits)
	}
}

func waitForStatus(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id, status string) {
	t.Helper()
	waitForQuery(t, ctx, pool, `SELECT status::text=$2 FROM transactions WHERE id=$1`, id, status)
}
func waitForQuery(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var ok bool
		if err := pool.QueryRow(ctx, query, args...).Scan(&ok); err == nil && ok {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("condition timed out: %s", query)
		case <-ticker.C:
		}
	}
}

func postJSON(t *testing.T, url, key string, body any, want int) domain.Transaction {
	t.Helper()
	status, payload := doPost(t, url, key, body)
	if status != want {
		t.Fatalf("POST %s status=%d body=%s", url, status, payload)
	}
	var result domain.Transaction
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func postJSONStatus(t *testing.T, url, key string, body any) int {
	t.Helper()
	status, _ := doPost(t, url, key, body)
	return status
}
func doPost(t *testing.T, url, key string, body any) (int, []byte) {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, responseBody
}
func newID(t *testing.T) string {
	t.Helper()
	value, err := id.New()
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func requiredEnv(t *testing.T, key string) string {
	t.Helper()
	value := os.Getenv(key)
	if value == "" {
		t.Skip(fmt.Sprintf("%s not set", key))
	}
	return value
}
