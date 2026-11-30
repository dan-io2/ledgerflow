package domain

import "testing"

func TestCreateTransactionNormalizeAndValidate(t *testing.T) {
	input := CreateTransaction{IdempotencyKey: " key ", CustomerID: " customer ", Type: " GAME_PURCHASE ", AmountMinor: 5999, Currency: " usd "}
	input.Normalize()
	if input.IdempotencyKey != "key" || input.CustomerID != "customer" || input.Type != "game_purchase" || input.Currency != "USD" {
		t.Fatalf("unexpected normalization: %+v", input)
	}
	if errors := input.Validate(); len(errors) != 0 {
		t.Fatalf("Validate() = %v", errors)
	}
}

func TestCreateTransactionValidationFields(t *testing.T) {
	input := CreateTransaction{Type: "unknown", Currency: "US", AmountMinor: 0}
	errors := input.Validate()
	for _, field := range []string{"Idempotency-Key", "customer_id", "amount_minor", "currency", "type"} {
		if errors[field] == "" {
			t.Errorf("missing error for %s", field)
		}
	}
}

func TestCreateRefundNormalizeAndValidate(t *testing.T) {
	input := CreateRefund{IdempotencyKey: " refund ", OriginalTransactionID: " original ", AmountMinor: 100, Currency: " usd "}
	input.Normalize()
	if input.IdempotencyKey != "refund" || input.OriginalTransactionID != "original" || input.Currency != "USD" {
		t.Fatalf("unexpected normalization: %+v", input)
	}
	if errors := input.Validate(); len(errors) != 0 {
		t.Fatalf("Validate() = %v", errors)
	}
}

func TestCreateRefundValidationFields(t *testing.T) {
	errors := (CreateRefund{}).Validate()
	for _, field := range []string{"Idempotency-Key", "original_transaction_id", "amount_minor", "currency"} {
		if errors[field] == "" {
			t.Errorf("missing error for %s", field)
		}
	}
}
