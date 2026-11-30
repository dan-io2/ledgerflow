package transaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/id"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) Create(ctx context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.Transaction{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	command, err := tx.Exec(ctx, `
		INSERT INTO transactions (id, idempotency_key, customer_id, product_id, type, status, amount_minor, currency, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (idempotency_key) DO NOTHING`,
		item.ID, item.IdempotencyKey, item.CustomerID, item.ProductID, item.Type, item.Status,
		item.AmountMinor, item.Currency, item.CreatedAt, item.UpdatedAt)
	if err != nil {
		return domain.Transaction{}, false, err
	}

	if command.RowsAffected() == 0 {
		existing, err := getByIdempotencyKey(ctx, tx, item.IdempotencyKey)
		if err != nil {
			return domain.Transaction{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.Transaction{}, false, err
		}
		return existing, false, nil
	}

	if err := appendOutboxAndAudit(ctx, tx, item); err != nil {
		return domain.Transaction{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Transaction{}, false, err
	}
	return item, true, nil
}

func appendOutboxAndAudit(ctx context.Context, tx pgx.Tx, item domain.Transaction) error {
	payload, err := json.Marshal(item)
	if err != nil {
		return err
	}
	eventID, err := id.New()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO outbox_events (id, aggregate_id, topic, event_type, payload)
		VALUES ($1, $2, 'transactions.v1', 'transaction.created', $3)`, eventID, item.ID, payload); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs (actor_type, actor_id, action, entity_type, entity_id, after_data)
		VALUES ('api', 'transaction-api', 'transaction.created', 'transaction', $1, $2)`, item.ID, payload)
	return err
}

func (r *PostgresRepository) CreateRefund(ctx context.Context, item domain.Transaction) (domain.Transaction, bool, error) {
	// The original purchase row lock serializes refund reservations. Read
	// Committed avoids surfacing serializable-retry errors to concurrent API
	// callers while preserving the remaining-refundable-amount invariant.
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.Transaction{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if item.OriginalTransactionID == nil {
		return domain.Transaction{}, false, domain.ErrNotFound
	}
	original, err := scanTransaction(tx.QueryRow(ctx, selectTransaction+` WHERE id = $1 FOR UPDATE`, *item.OriginalTransactionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, false, domain.ErrNotFound
	}
	if err != nil {
		return domain.Transaction{}, false, err
	}

	// Recheck after taking the original transaction lock so concurrent identical
	// refund requests return the already-created refund rather than over-reserving.
	existing, err := getByIdempotencyKey(ctx, tx, item.IdempotencyKey)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return domain.Transaction{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) && !errors.Is(err, domain.ErrNotFound) {
		return domain.Transaction{}, false, err
	}

	if original.Status != "completed" || original.Type == "refund" {
		return domain.Transaction{}, false, domain.ErrOriginalNotCompleted
	}
	if original.Currency != item.Currency {
		return domain.Transaction{}, false, domain.ErrCurrencyMismatch
	}
	var reserved int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(amount_minor), 0) FROM transactions
		WHERE original_transaction_id = $1 AND type = 'refund' AND status IN ('pending', 'processing', 'completed')`, original.ID).Scan(&reserved); err != nil {
		return domain.Transaction{}, false, err
	}
	if item.AmountMinor > original.AmountMinor-reserved {
		return domain.Transaction{}, false, domain.ErrRefundExceedsAmount
	}

	item.CustomerID = original.CustomerID
	item.ProductID = original.ProductID
	if _, err := tx.Exec(ctx, `INSERT INTO transactions
		(id, idempotency_key, customer_id, product_id, original_transaction_id, type, status, amount_minor, currency, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,'refund','pending',$6,$7,$8,$9)`,
		item.ID, item.IdempotencyKey, item.CustomerID, item.ProductID, item.OriginalTransactionID,
		item.AmountMinor, item.Currency, item.CreatedAt, item.UpdatedAt); err != nil {
		return domain.Transaction{}, false, err
	}
	if err := appendOutboxAndAudit(ctx, tx, item); err != nil {
		return domain.Transaction{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Transaction{}, false, err
	}
	return item, true, nil
}

func getByIdempotencyKey(ctx context.Context, tx pgx.Tx, key string) (domain.Transaction, error) {
	item, err := scanTransaction(tx.QueryRow(ctx, selectTransaction+` WHERE idempotency_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, domain.ErrNotFound) {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return item, err
}

func (r *PostgresRepository) GetByID(ctx context.Context, transactionID string) (domain.Transaction, error) {
	item, err := scanTransaction(r.pool.QueryRow(ctx, selectTransaction+` WHERE id = $1`, transactionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return item, err
}

func (r *PostgresRepository) List(ctx context.Context, filter domain.ListFilter) (domain.TransactionPage, error) {
	rows, err := r.pool.Query(ctx, selectTransaction+`
		WHERE ($1 = '' OR status::text = $1) AND ($2 = '' OR type::text = $2)
		ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`, filter.Status, filter.Type, filter.Limit, filter.Offset)
	if err != nil {
		return domain.TransactionPage{}, err
	}
	defer rows.Close()
	items := make([]domain.Transaction, 0)
	for rows.Next() {
		item, err := scanTransaction(rows)
		if err != nil {
			return domain.TransactionPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return domain.TransactionPage{}, err
	}
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM transactions WHERE ($1 = '' OR status::text = $1) AND ($2 = '' OR type::text = $2)`, filter.Status, filter.Type).Scan(&total); err != nil {
		return domain.TransactionPage{}, err
	}
	return domain.TransactionPage{Items: items, Limit: filter.Limit, Offset: filter.Offset, Total: total}, nil
}

func (r *PostgresRepository) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

const selectTransaction = `SELECT id, idempotency_key, customer_id, product_id, original_transaction_id,
	type, status, amount_minor, currency, created_at, updated_at FROM transactions`

type rowScanner interface{ Scan(...any) error }

func scanTransaction(row rowScanner) (domain.Transaction, error) {
	var item domain.Transaction
	err := row.Scan(&item.ID, &item.IdempotencyKey, &item.CustomerID, &item.ProductID,
		&item.OriginalTransactionID, &item.Type, &item.Status, &item.AmountMinor,
		&item.Currency, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("scan transaction: %w", err)
	}
	return item, nil
}
