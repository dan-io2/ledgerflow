package transaction

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/example/ledgerflow/internal/domain"
)

type errorRepository struct{ err error }

func (r *errorRepository) Create(context.Context, domain.Transaction) (domain.Transaction, bool, error) {
	return domain.Transaction{}, false, r.err
}
func (r *errorRepository) CreateRefund(context.Context, domain.Transaction) (domain.Transaction, bool, error) {
	return domain.Transaction{}, false, r.err
}
func (r *errorRepository) GetByID(context.Context, string) (domain.Transaction, error) {
	return domain.Transaction{}, r.err
}
func (r *errorRepository) List(context.Context, domain.ListFilter) (domain.TransactionPage, error) {
	return domain.TransactionPage{}, r.err
}
func (r *errorRepository) Ping(context.Context) error { return r.err }

type memoryRepository struct {
	mu    sync.Mutex
	items map[string]domain.Transaction
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{items: make(map[string]domain.Transaction)}
}

func (r *memoryRepository) Create(_ context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.items[item.IdempotencyKey]; ok {
		return existing, false, nil
	}
	r.items[item.IdempotencyKey] = item
	return item, true, nil
}

func (r *memoryRepository) CreateRefund(_ context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.items[item.IdempotencyKey]; ok {
		return existing, false, nil
	}
	item.CustomerID = "00000000-0000-4000-8000-000000000001"
	r.items[item.IdempotencyKey] = item
	return item, true, nil
}

func (r *memoryRepository) GetByID(_ context.Context, id string) (domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, item := range r.items {
		if item.ID == id {
			return item, nil
		}
	}
	return domain.Transaction{}, domain.ErrNotFound
}

func (r *memoryRepository) List(_ context.Context, filter domain.ListFilter) (domain.TransactionPage, error) {
	return domain.TransactionPage{Items: []domain.Transaction{}, Limit: filter.Limit, Offset: filter.Offset}, nil
}
func (r *memoryRepository) Ping(context.Context) error { return nil }

func validInput() domain.CreateTransaction {
	productID := "10000000-0000-4000-8000-000000000001"
	return domain.CreateTransaction{
		IdempotencyKey: "checkout-123", CustomerID: "00000000-0000-4000-8000-000000000001",
		ProductID: &productID, Type: "game_purchase", AmountMinor: 6999, Currency: "usd",
	}
}

func TestCreateTransaction(t *testing.T) {
	service := NewService(newMemoryRepository())
	item, created, validationErrors, err := service.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(validationErrors) != 0 {
		t.Fatalf("validation errors = %v", validationErrors)
	}
	if !created {
		t.Fatal("created = false, want true")
	}
	if item.Status != "pending" {
		t.Errorf("status = %q, want pending", item.Status)
	}
	if item.Currency != "USD" {
		t.Errorf("currency = %q, want USD", item.Currency)
	}
}

func TestCreateRejectsInvalidAmount(t *testing.T) {
	service := NewService(newMemoryRepository())
	input := validInput()
	input.AmountMinor = 0
	_, _, validationErrors, err := service.Create(context.Background(), input)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if validationErrors["amount_minor"] == "" {
		t.Fatalf("missing amount validation: %v", validationErrors)
	}
}

func TestCreateIsIdempotent(t *testing.T) {
	service := NewService(newMemoryRepository())
	first, firstCreated, _, err := service.Create(context.Background(), validInput())
	if err != nil || !firstCreated {
		t.Fatalf("first Create() = created %v, error %v", firstCreated, err)
	}
	second, secondCreated, _, err := service.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("second Create() error = %v", err)
	}
	if secondCreated {
		t.Fatal("second created = true, want false")
	}
	if first.ID != second.ID {
		t.Errorf("IDs differ: %s != %s", first.ID, second.ID)
	}
}

func TestCreateRejectsIdempotencyKeyReuseWithDifferentPayload(t *testing.T) {
	service := NewService(newMemoryRepository())
	if _, _, _, err := service.Create(context.Background(), validInput()); err != nil {
		t.Fatal(err)
	}
	changed := validInput()
	changed.AmountMinor = 7999
	_, _, _, err := service.Create(context.Background(), changed)
	if !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("error = %v, want idempotency conflict", err)
	}
}

func TestConcurrentDuplicateRequestsCreateOnce(t *testing.T) {
	service := NewService(newMemoryRepository())
	const workers = 16
	var wait sync.WaitGroup
	created := make(chan bool, workers)
	errorsFound := make(chan error, workers)
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, wasCreated, _, err := service.Create(context.Background(), validInput())
			created <- wasCreated
			errorsFound <- err
		}()
	}
	wait.Wait()
	close(created)
	close(errorsFound)
	createdCount := 0
	for value := range created {
		if value {
			createdCount++
		}
	}
	for err := range errorsFound {
		if err != nil {
			t.Errorf("Create() error = %v", err)
		}
	}
	if createdCount != 1 {
		t.Errorf("created count = %d, want 1", createdCount)
	}
}

func validRefundInput() domain.CreateRefund {
	return domain.CreateRefund{IdempotencyKey: "refund-123", OriginalTransactionID: "purchase-123", AmountMinor: 1000, Currency: "usd"}
}

func TestCreateRefundAndReplay(t *testing.T) {
	service := NewService(newMemoryRepository())
	first, created, validation, err := service.CreateRefund(context.Background(), validRefundInput())
	if err != nil || !created || len(validation) > 0 || first.Type != "refund" || first.Currency != "USD" {
		t.Fatalf("first=%+v,%v,%v,%v", first, created, validation, err)
	}
	second, created, _, err := service.CreateRefund(context.Background(), validRefundInput())
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("replay=%+v,%v,%v", second, created, err)
	}
	changed := validRefundInput()
	changed.AmountMinor = 2000
	if _, _, _, err := service.CreateRefund(context.Background(), changed); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("conflict err=%v", err)
	}
}

func TestCreateRefundValidationAndRepositoryError(t *testing.T) {
	service := NewService(newMemoryRepository())
	if _, _, fields, err := service.CreateRefund(context.Background(), domain.CreateRefund{}); err != nil || len(fields) != 4 {
		t.Fatalf("validation=%v,%v", fields, err)
	}
	want := errors.New("database failed")
	service = NewService(&errorRepository{err: want})
	if _, _, _, err := service.CreateRefund(context.Background(), validRefundInput()); !errors.Is(err, want) {
		t.Fatalf("error=%v", err)
	}
}

func TestServiceGetListAndHealth(t *testing.T) {
	repository := newMemoryRepository()
	service := NewService(repository)
	created, _, _, _ := service.Create(context.Background(), validInput())
	if item, err := service.Get(context.Background(), created.ID); err != nil || item.ID != created.ID {
		t.Fatalf("Get()=%+v,%v", item, err)
	}
	page, fields, err := service.List(context.Background(), domain.ListFilter{})
	if err != nil || len(fields) > 0 || page.Limit != 25 {
		t.Fatalf("List()=%+v,%v,%v", page, fields, err)
	}
	if err := service.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []domain.ListFilter{{Limit: 101}, {Limit: -1}, {Offset: -1}, {Status: "unknown"}} {
		if _, fields, err := service.List(context.Background(), filter); err != nil || len(fields) == 0 {
			t.Errorf("List(%+v) fields=%v err=%v", filter, fields, err)
		}
	}
}

func TestServicePropagatesRepositoryErrors(t *testing.T) {
	want := errors.New("database failed")
	service := NewService(&errorRepository{err: want})
	if _, _, _, err := service.Create(context.Background(), validInput()); !errors.Is(err, want) {
		t.Errorf("Create error=%v", err)
	}
	if _, err := service.Get(context.Background(), "id"); !errors.Is(err, want) {
		t.Errorf("Get error=%v", err)
	}
	if _, _, err := service.List(context.Background(), domain.ListFilter{}); !errors.Is(err, want) {
		t.Errorf("List error=%v", err)
	}
	if err := service.Health(context.Background()); !errors.Is(err, want) {
		t.Errorf("Health error=%v", err)
	}
}
