package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/event"
)

type Result struct {
	Duplicate bool
	PostingID string
}

type Store interface {
	Process(context.Context, event.Envelope, domain.Transaction) (Result, error)
	RecordFailure(context.Context, event.Envelope, []byte, error) error
}

type Handler struct{ store Store }

func NewHandler(store Store) *Handler { return &Handler{store: store} }

type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

func IsPermanent(err error) bool {
	var permanent *PermanentError
	return errors.As(err, &permanent)
}

func (h *Handler) Handle(ctx context.Context, payload []byte) (event.Envelope, Result, error) {
	envelope, err := event.Decode(payload)
	if err != nil {
		return event.Envelope{}, Result{}, &PermanentError{Err: fmt.Errorf("invalid event envelope: %w", err)}
	}
	if envelope.Type != "transaction.created" {
		return envelope, Result{}, &PermanentError{Err: fmt.Errorf("unsupported event type %q", envelope.Type)}
	}
	var transaction domain.Transaction
	if err := json.Unmarshal(envelope.Data, &transaction); err != nil {
		return envelope, Result{}, &PermanentError{Err: fmt.Errorf("invalid transaction data: %w", err)}
	}
	if err := validateTransaction(envelope, transaction); err != nil {
		return envelope, Result{}, &PermanentError{Err: err}
	}
	result, err := h.store.Process(ctx, envelope, transaction)
	return envelope, result, err
}

func (h *Handler) RecordFailure(ctx context.Context, envelope event.Envelope, payload []byte, failure error) error {
	return h.store.RecordFailure(ctx, envelope, payload, failure)
}

func validateTransaction(envelope event.Envelope, transaction domain.Transaction) error {
	if transaction.ID == "" || transaction.ID != envelope.AggregateID {
		return errors.New("transaction id does not match aggregate id")
	}
	if transaction.AmountMinor <= 0 {
		return errors.New("transaction amount must be positive")
	}
	if len(transaction.Currency) != 3 {
		return errors.New("transaction currency must be a three-letter code")
	}
	switch transaction.Type {
	case "game_purchase", "subscription_purchase", "subscription_renewal":
		if transaction.OriginalTransactionID != nil {
			return errors.New("purchase cannot reference an original transaction")
		}
	case "refund":
		if transaction.OriginalTransactionID == nil {
			return errors.New("refund must reference an original transaction")
		}
	default:
		return errors.New("unsupported transaction type")
	}
	return nil
}
