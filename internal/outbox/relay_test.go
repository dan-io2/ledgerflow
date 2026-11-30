package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	messages                                      []Message
	claimErr, errorMarkPublished, errorMarkFailed error
	published, failed                             []string
}

func (s *fakeStore) Claim(context.Context, string, int, time.Duration) ([]Message, error) {
	return s.messages, s.claimErr
}
func (s *fakeStore) MarkPublished(_ context.Context, _ string, id string) error {
	s.published = append(s.published, id)
	return s.errorMarkPublished
}
func (s *fakeStore) MarkFailed(_ context.Context, _ string, id string, _ error) error {
	s.failed = append(s.failed, id)
	return s.errorMarkFailed
}

type fakePublisher struct {
	err      error
	payloads [][]byte
}

func (p *fakePublisher) Publish(_ context.Context, _, _ string, payload []byte) error {
	p.payloads = append(p.payloads, payload)
	return p.err
}

func message() Message {
	return Message{ID: "event-1", AggregateID: "tx-1", Topic: "transactions.v1", EventType: "transaction.created", Payload: json.RawMessage(`{"id":"tx-1"}`), CreatedAt: time.Unix(1, 0).UTC()}
}

func TestRelayPublishesAndMarksEvent(t *testing.T) {
	store, publisher := &fakeStore{messages: []Message{message()}}, &fakePublisher{}
	count, err := NewRelay(store, publisher, "worker", 10, time.Minute).RunOnce(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("RunOnce() = %d, %v", count, err)
	}
	if len(store.published) != 1 || len(store.failed) != 0 {
		t.Fatalf("store calls = %+v/%+v", store.published, store.failed)
	}
	var envelope map[string]any
	if err := json.Unmarshal(publisher.payloads[0], &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope["id"] != "event-1" || envelope["spec_version"] != float64(1) {
		t.Fatalf("envelope = %v", envelope)
	}
}

func TestRelayRecordsPublishFailure(t *testing.T) {
	store, publisher := &fakeStore{messages: []Message{message()}}, &fakePublisher{err: errors.New("broker down")}
	count, err := NewRelay(store, publisher, "worker", 10, time.Minute).RunOnce(context.Background())
	if err == nil || count != 0 || len(store.failed) != 1 {
		t.Fatalf("RunOnce() = %d,%v failed=%v", count, err, store.failed)
	}
}

func TestRelayReportsClaimAndMarkFailures(t *testing.T) {
	store := &fakeStore{claimErr: errors.New("database down")}
	if _, err := NewRelay(store, &fakePublisher{}, "worker", 10, time.Minute).RunOnce(context.Background()); err == nil {
		t.Fatal("claim error ignored")
	}
	store = &fakeStore{messages: []Message{message()}, errorMarkPublished: errors.New("lease lost")}
	if count, err := NewRelay(store, &fakePublisher{}, "worker", 10, time.Minute).RunOnce(context.Background()); err == nil || count != 0 {
		t.Fatalf("mark result=%d,%v", count, err)
	}
}

func TestRelayHandlesInvalidPayloadAndMarkFailure(t *testing.T) {
	invalid := message()
	invalid.Payload = json.RawMessage(`invalid`)
	store := &fakeStore{messages: []Message{invalid}, errorMarkFailed: errors.New("mark failed")}
	if count, err := NewRelay(store, &fakePublisher{}, "worker", 10, time.Minute).RunOnce(context.Background()); err == nil || count != 0 {
		t.Fatalf("result=%d,%v", count, err)
	}
}
