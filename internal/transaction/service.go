package transaction

import (
	"context"
	"fmt"
	"time"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/id"
)

type Service struct {
	repository Repository
	now        func() time.Time
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository, now: time.Now}
}

func (s *Service) Create(ctx context.Context, input domain.CreateTransaction) (domain.Transaction, bool, map[string]string, error) {
	input.Normalize()
	if validationErrors := input.Validate(); len(validationErrors) > 0 {
		return domain.Transaction{}, false, validationErrors, nil
	}

	transactionID, err := id.New()
	if err != nil {
		return domain.Transaction{}, false, nil, err
	}
	now := s.now().UTC()
	created, wasCreated, err := s.repository.Create(ctx, domain.Transaction{
		ID:             transactionID,
		IdempotencyKey: input.IdempotencyKey,
		CustomerID:     input.CustomerID,
		ProductID:      input.ProductID,
		Type:           input.Type,
		Status:         "pending",
		AmountMinor:    input.AmountMinor,
		Currency:       input.Currency,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		return domain.Transaction{}, false, nil, fmt.Errorf("create transaction: %w", err)
	}
	if !wasCreated && !sameRequest(created, input) {
		return domain.Transaction{}, false, nil, domain.ErrIdempotencyConflict
	}
	return created, wasCreated, nil, nil
}

func (s *Service) CreateRefund(ctx context.Context, input domain.CreateRefund) (domain.Transaction, bool, map[string]string, error) {
	input.Normalize()
	if validationErrors := input.Validate(); len(validationErrors) > 0 {
		return domain.Transaction{}, false, validationErrors, nil
	}
	transactionID, err := id.New()
	if err != nil {
		return domain.Transaction{}, false, nil, err
	}
	now := s.now().UTC()
	created, wasCreated, err := s.repository.CreateRefund(ctx, domain.Transaction{
		ID: transactionID, IdempotencyKey: input.IdempotencyKey,
		OriginalTransactionID: &input.OriginalTransactionID, Type: "refund", Status: "pending",
		AmountMinor: input.AmountMinor, Currency: input.Currency, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return domain.Transaction{}, false, nil, fmt.Errorf("create refund: %w", err)
	}
	if !wasCreated && !sameRefundRequest(created, input) {
		return domain.Transaction{}, false, nil, domain.ErrIdempotencyConflict
	}
	return created, wasCreated, nil, nil
}

func (s *Service) Get(ctx context.Context, transactionID string) (domain.Transaction, error) {
	return s.repository.GetByID(ctx, transactionID)
}

func (s *Service) List(ctx context.Context, filter domain.ListFilter) (domain.TransactionPage, map[string]string, error) {
	errs := make(map[string]string)
	if filter.Limit == 0 {
		filter.Limit = 25
	}
	if filter.Limit < 1 || filter.Limit > 100 {
		errs["limit"] = "must be between 1 and 100"
	}
	if filter.Offset < 0 {
		errs["offset"] = "must be zero or greater"
	}
	if filter.Status != "" && filter.Status != "pending" && filter.Status != "processing" && filter.Status != "completed" && filter.Status != "failed" {
		errs["status"] = "is invalid"
	}
	if len(errs) > 0 {
		return domain.TransactionPage{}, errs, nil
	}
	page, err := s.repository.List(ctx, filter)
	return page, nil, err
}

func (s *Service) Health(ctx context.Context) error { return s.repository.Ping(ctx) }

func sameRequest(existing domain.Transaction, requested domain.CreateTransaction) bool {
	if existing.CustomerID != requested.CustomerID || existing.Type != requested.Type ||
		existing.AmountMinor != requested.AmountMinor || existing.Currency != requested.Currency {
		return false
	}
	if existing.ProductID == nil || requested.ProductID == nil {
		return existing.ProductID == nil && requested.ProductID == nil
	}
	return *existing.ProductID == *requested.ProductID
}

func sameRefundRequest(existing domain.Transaction, requested domain.CreateRefund) bool {
	return existing.OriginalTransactionID != nil &&
		*existing.OriginalTransactionID == requested.OriginalTransactionID &&
		existing.AmountMinor == requested.AmountMinor && existing.Currency == requested.Currency
}
