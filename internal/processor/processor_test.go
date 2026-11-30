package processor

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/event"
)

type fakeStore struct {
	result                Result
	processErr, recordErr error
	processed             domain.Transaction
	failure               error
}

func (s *fakeStore) Process(_ context.Context, _ event.Envelope, transaction domain.Transaction) (Result, error) {
	s.processed = transaction
	return s.result, s.processErr
}
func (s *fakeStore) RecordFailure(_ context.Context, _ event.Envelope, _ []byte, err error) error {
	s.failure = err
	return s.recordErr
}

func validPayload(t *testing.T, transaction domain.Transaction) []byte {
	t.Helper()
	data, err := json.Marshal(transaction)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(event.Envelope{SpecVersion: 1, ID: "event-1", Type: "transaction.created", AggregateID: transaction.ID, OccurredAt: time.Unix(1, 0), Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestHandleValidTransaction(t *testing.T) {
	store := &fakeStore{result: Result{PostingID: "event-1"}}
	handler := NewHandler(store)
	envelope, result, err := handler.Handle(context.Background(), validPayload(t, domain.Transaction{ID: "tx-1", Type: "game_purchase", AmountMinor: 5999, Currency: "USD"}))
	if err != nil || envelope.ID != "event-1" || result.PostingID != "event-1" || store.processed.ID != "tx-1" {
		t.Fatalf("Handle()=%+v,%+v,%v", envelope, result, err)
	}
}

func TestHandleReturnsTransientStoreError(t *testing.T) {
	want := errors.New("database unavailable")
	handler := NewHandler(&fakeStore{processErr: want})
	_, _, err := handler.Handle(context.Background(), validPayload(t, domain.Transaction{ID: "tx-1", Type: "game_purchase", AmountMinor: 1, Currency: "USD"}))
	if !errors.Is(err, want) || IsPermanent(err) {
		t.Fatalf("error=%v", err)
	}
}

func TestHandleRejectsInvalidEvents(t *testing.T) {
	original := "purchase"
	tests := [][]byte{
		[]byte(`not-json`),
		validPayload(t, domain.Transaction{ID: "tx-1", Type: "unknown", AmountMinor: 1, Currency: "USD"}),
		validPayload(t, domain.Transaction{ID: "tx-1", Type: "game_purchase", AmountMinor: 0, Currency: "USD"}),
		validPayload(t, domain.Transaction{ID: "tx-1", Type: "game_purchase", AmountMinor: 1, Currency: "US"}),
		validPayload(t, domain.Transaction{ID: "tx-1", Type: "game_purchase", OriginalTransactionID: &original, AmountMinor: 1, Currency: "USD"}),
		validPayload(t, domain.Transaction{ID: "tx-1", Type: "refund", AmountMinor: 1, Currency: "USD"}),
	}
	for _, payload := range tests {
		if _, _, err := NewHandler(&fakeStore{}).Handle(context.Background(), payload); err == nil || !IsPermanent(err) {
			t.Errorf("payload accepted: %s, err=%v", payload, err)
		}
	}

	transaction := domain.Transaction{ID: "tx-1", Type: "refund", OriginalTransactionID: &original, AmountMinor: 1, Currency: "USD"}
	payload := validPayload(t, transaction)
	var env event.Envelope
	_ = json.Unmarshal(payload, &env)
	env.Type = "other"
	payload, _ = json.Marshal(env)
	if _, _, err := NewHandler(&fakeStore{}).Handle(context.Background(), payload); err == nil || !IsPermanent(err) {
		t.Fatalf("unsupported type err=%v", err)
	}
	env.Type = "transaction.created"
	env.AggregateID = "different"
	payload, _ = json.Marshal(env)
	if _, _, err := NewHandler(&fakeStore{}).Handle(context.Background(), payload); err == nil || !IsPermanent(err) {
		t.Fatalf("mismatch err=%v", err)
	}
}

func TestRecordFailureDelegates(t *testing.T) {
	want := errors.New("failure")
	store := &fakeStore{}
	if err := NewHandler(store).RecordFailure(context.Background(), event.Envelope{}, nil, want); err != nil || !errors.Is(store.failure, want) {
		t.Fatalf("RecordFailure()=%v", err)
	}
}
