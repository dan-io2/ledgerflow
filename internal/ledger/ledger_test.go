package ledger

import (
	"github.com/example/ledgerflow/internal/domain"
	"testing"
)

func TestBuildPurchasePosting(t *testing.T) {
	posting, err := Build(domain.Transaction{ID: "purchase", Type: "game_purchase", AmountMinor: 5999, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if posting.DebitTotal != 5999 || posting.CreditTotal != 5999 {
		t.Fatalf("totals = %d/%d", posting.DebitTotal, posting.CreditTotal)
	}
	if posting.Entries[0].AccountCode != SettlementReceivableUSD || posting.Entries[0].Side != "debit" {
		t.Fatalf("unexpected debit: %+v", posting.Entries[0])
	}
	if posting.Entries[1].AccountCode != MarketplaceRevenueUSD || posting.Entries[1].Side != "credit" {
		t.Fatalf("unexpected credit: %+v", posting.Entries[1])
	}
}

func TestBuildRefundReversesPurchase(t *testing.T) {
	original := "purchase"
	posting, err := Build(domain.Transaction{ID: "refund", Type: "refund", OriginalTransactionID: &original, AmountMinor: 2500, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if posting.Entries[0].AccountCode != MarketplaceRevenueUSD || posting.Entries[0].Side != "debit" {
		t.Fatalf("unexpected refund debit: %+v", posting.Entries[0])
	}
	if posting.Entries[1].AccountCode != SettlementReceivableUSD || posting.Entries[1].Side != "credit" {
		t.Fatalf("unexpected refund credit: %+v", posting.Entries[1])
	}
}

func TestBuildRejectsInvalidTransactions(t *testing.T) {
	tests := []domain.Transaction{{Type: "game_purchase", AmountMinor: 0, Currency: "USD"}, {Type: "game_purchase", AmountMinor: 1, Currency: "EUR"}, {Type: "unknown", AmountMinor: 1, Currency: "USD"}}
	for _, input := range tests {
		if _, err := Build(input); err == nil {
			t.Errorf("Build(%+v) succeeded", input)
		}
	}
}

func TestPostingValidateRejectsInvalidEntries(t *testing.T) {
	tests := []Posting{
		{Currency: "USD", DebitTotal: 1, CreditTotal: 1, Entries: []Entry{{Side: "invalid", AmountMinor: 1, Currency: "USD"}}},
		{Currency: "USD", DebitTotal: 1, CreditTotal: 1, Entries: []Entry{{Side: "debit", AmountMinor: -1, Currency: "USD"}}},
		{Currency: "USD", DebitTotal: 1, CreditTotal: 1, Entries: []Entry{{Side: "debit", AmountMinor: 1, Currency: "USD"}, {Side: "credit", AmountMinor: 2, Currency: "USD"}}},
	}
	for _, posting := range tests {
		if err := posting.Validate(); err == nil {
			t.Errorf("Validate(%+v) succeeded", posting)
		}
	}
}
