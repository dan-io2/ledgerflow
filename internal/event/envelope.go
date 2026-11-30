package event

import (
	"encoding/json"
	"errors"
	"time"
)

const SpecVersion = 1

type Envelope struct {
	SpecVersion int             `json:"spec_version"`
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	AggregateID string          `json:"aggregate_id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Data        json.RawMessage `json:"data"`
}

func (e Envelope) Validate() error {
	if e.SpecVersion != SpecVersion {
		return errors.New("unsupported event spec version")
	}
	if e.ID == "" {
		return errors.New("event id is required")
	}
	if e.Type == "" {
		return errors.New("event type is required")
	}
	if e.AggregateID == "" {
		return errors.New("aggregate id is required")
	}
	if len(e.Data) == 0 || !json.Valid(e.Data) {
		return errors.New("event data must be valid JSON")
	}
	return nil
}

func Decode(payload []byte) (Envelope, error) {
	var envelope Envelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return Envelope{}, err
	}
	if err := envelope.Validate(); err != nil {
		return Envelope{}, err
	}
	return envelope, nil
}
