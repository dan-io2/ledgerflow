package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/example/ledgerflow/internal/event"
)

type Message struct {
	ID          string
	AggregateID string
	Topic       string
	EventType   string
	Payload     json.RawMessage
	CreatedAt   time.Time
}

type Store interface {
	Claim(context.Context, string, int, time.Duration) ([]Message, error)
	MarkPublished(context.Context, string, string) error
	MarkFailed(context.Context, string, string, error) error
}

type Publisher interface {
	Publish(context.Context, string, string, []byte) error
}

type Relay struct {
	store     Store
	publisher Publisher
	workerID  string
	batchSize int
	lease     time.Duration
}

func NewRelay(store Store, publisher Publisher, workerID string, batchSize int, lease time.Duration) *Relay {
	return &Relay{store: store, publisher: publisher, workerID: workerID, batchSize: batchSize, lease: lease}
}

func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	messages, err := r.store.Claim(ctx, r.workerID, r.batchSize, r.lease)
	if err != nil {
		return 0, fmt.Errorf("claim outbox events: %w", err)
	}
	published := 0
	var failures []error
	for _, message := range messages {
		envelope := event.Envelope{SpecVersion: event.SpecVersion, ID: message.ID, Type: message.EventType,
			AggregateID: message.AggregateID, OccurredAt: message.CreatedAt, Data: message.Payload}
		payload, marshalErr := json.Marshal(envelope)
		if marshalErr != nil {
			failures = append(failures, marshalErr)
			_ = r.store.MarkFailed(ctx, r.workerID, message.ID, marshalErr)
			continue
		}
		if err := r.publisher.Publish(ctx, message.Topic, message.AggregateID, payload); err != nil {
			failures = append(failures, err)
			if markErr := r.store.MarkFailed(ctx, r.workerID, message.ID, err); markErr != nil {
				failures = append(failures, markErr)
			}
			continue
		}
		if err := r.store.MarkPublished(ctx, r.workerID, message.ID); err != nil {
			// Publication succeeded but marking failed. Lease expiry intentionally
			// causes another publication; downstream idempotency makes that safe.
			failures = append(failures, err)
			continue
		}
		published++
	}
	return published, errors.Join(failures...)
}
