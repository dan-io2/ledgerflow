package event

import (
	"encoding/json"
	"testing"
)

func TestDecodeValidEnvelope(t *testing.T) {
	payload := []byte(`{"spec_version":1,"id":"event","type":"transaction.created","aggregate_id":"transaction","data":{"amount_minor":1}}`)
	envelope, err := Decode(payload)
	if err != nil || envelope.ID != "event" {
		t.Fatalf("Decode() = %+v, %v", envelope, err)
	}
}

func TestDecodeRejectsMalformedEnvelopes(t *testing.T) {
	tests := [][]byte{[]byte(`not-json`), []byte(`{"spec_version":2,"id":"x","type":"x","aggregate_id":"x","data":{}}`), []byte(`{"spec_version":1,"type":"x","aggregate_id":"x","data":{}}`), []byte(`{"spec_version":1,"id":"x","aggregate_id":"x","data":{}}`), []byte(`{"spec_version":1,"id":"x","type":"x","data":{}}`)}
	for _, payload := range tests {
		if _, err := Decode(payload); err == nil {
			t.Errorf("Decode(%s) succeeded", payload)
		}
	}
	invalidData := Envelope{SpecVersion: 1, ID: "x", Type: "x", AggregateID: "x", Data: json.RawMessage(`no`)}
	if err := invalidData.Validate(); err == nil {
		t.Fatal("invalid data accepted")
	}
}
