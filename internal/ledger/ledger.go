package ledger

import (
	"errors"
	"fmt"

	"github.com/example/ledgerflow/internal/domain"
)

const (
	SettlementReceivableUSD = "SETTLEMENT_RECEIVABLE_USD"
	MarketplaceRevenueUSD   = "MARKETPLACE_REVENUE_USD"
)

type Entry struct {
	AccountCode string
	Side        string
	AmountMinor int64
	Currency    string
}

type Posting struct {
	TransactionID string
	Description   string
	Currency      string
	DebitTotal    int64
	CreditTotal   int64
	Entries       []Entry
}

func Build(transaction domain.Transaction) (Posting, error) {
	if transaction.AmountMinor <= 0 {
		return Posting{}, errors.New("amount must be positive")
	}
	if transaction.Currency != "USD" {
		return Posting{}, errors.New("only USD ledger accounts are configured")
	}
	posting := Posting{TransactionID: transaction.ID, Currency: transaction.Currency,
		DebitTotal: transaction.AmountMinor, CreditTotal: transaction.AmountMinor}
	switch transaction.Type {
	case "game_purchase", "subscription_purchase", "subscription_renewal":
		posting.Description = fmt.Sprintf("Recognize %s", transaction.Type)
		posting.Entries = []Entry{
			{AccountCode: SettlementReceivableUSD, Side: "debit", AmountMinor: transaction.AmountMinor, Currency: transaction.Currency},
			{AccountCode: MarketplaceRevenueUSD, Side: "credit", AmountMinor: transaction.AmountMinor, Currency: transaction.Currency},
		}
	case "refund":
		posting.Description = "Reverse marketplace revenue for refund"
		posting.Entries = []Entry{
			{AccountCode: MarketplaceRevenueUSD, Side: "debit", AmountMinor: transaction.AmountMinor, Currency: transaction.Currency},
			{AccountCode: SettlementReceivableUSD, Side: "credit", AmountMinor: transaction.AmountMinor, Currency: transaction.Currency},
		}
	default:
		return Posting{}, fmt.Errorf("unsupported transaction type %q", transaction.Type)
	}
	if err := posting.Validate(); err != nil {
		return Posting{}, err
	}
	return posting, nil
}

func (p Posting) Validate() error {
	var debits, credits int64
	for _, entry := range p.Entries {
		if entry.AmountMinor <= 0 || entry.Currency != p.Currency {
			return errors.New("invalid ledger entry")
		}
		switch entry.Side {
		case "debit":
			debits += entry.AmountMinor
		case "credit":
			credits += entry.AmountMinor
		default:
			return errors.New("invalid ledger side")
		}
	}
	if debits == 0 || debits != credits || debits != p.DebitTotal || credits != p.CreditTotal {
		return errors.New("posting is not balanced")
	}
	return nil
}
