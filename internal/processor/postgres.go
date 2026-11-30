package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/example/ledgerflow/internal/domain"
	"github.com/example/ledgerflow/internal/event"
	"github.com/example/ledgerflow/internal/ledger"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

func (s *PostgresStore) Process(ctx context.Context, envelope event.Envelope, eventTransaction domain.Transaction) (Result, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var eventStatus string
	err = tx.QueryRow(ctx, `INSERT INTO transaction_events
		(id,event_id,transaction_id,event_type,status,attempt_count,payload)
		VALUES ($1,$1,$2,$3,'processing',1,$4)
		ON CONFLICT (event_id) DO UPDATE SET attempt_count=transaction_events.attempt_count+1
		RETURNING status`, envelope.ID, envelope.AggregateID, envelope.Type, envelope.Data).Scan(&eventStatus)
	if err != nil {
		return Result{}, err
	}
	if eventStatus == "processed" || eventStatus == "failed" {
		if err := tx.Commit(ctx); err != nil {
			return Result{}, err
		}
		return Result{Duplicate: true}, nil
	}

	canonical, err := loadTransactionForUpdate(ctx, tx, envelope.AggregateID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, &PermanentError{Err: domain.ErrNotFound}
	}
	if err != nil {
		return Result{}, err
	}
	if canonical.Type != eventTransaction.Type || canonical.AmountMinor != eventTransaction.AmountMinor || canonical.Currency != eventTransaction.Currency {
		return Result{}, &PermanentError{Err: errors.New("event data does not match canonical transaction")}
	}
	if canonical.Status == "completed" {
		if _, err := tx.Exec(ctx, `UPDATE transaction_events SET status='processed',processed_at=now() WHERE event_id=$1`, envelope.ID); err != nil {
			return Result{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Result{}, err
		}
		return Result{Duplicate: true}, nil
	}
	if canonical.Status != "pending" {
		return Result{}, &PermanentError{Err: fmt.Errorf("invalid transaction state %q", canonical.Status)}
	}
	if canonical.Type == "refund" {
		if canonical.OriginalTransactionID == nil {
			return Result{}, &PermanentError{Err: errors.New("refund missing original transaction")}
		}
		var originalStatus string
		if err := tx.QueryRow(ctx, `SELECT status::text FROM transactions WHERE id=$1 FOR UPDATE`, *canonical.OriginalTransactionID).Scan(&originalStatus); err != nil {
			return Result{}, err
		}
		if originalStatus != "completed" {
			return Result{}, &PermanentError{Err: domain.ErrOriginalNotCompleted}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE transactions SET status='processing',updated_at=now() WHERE id=$1`, canonical.ID); err != nil {
		return Result{}, err
	}

	posting, err := ledger.Build(canonical)
	if err != nil {
		return Result{}, &PermanentError{Err: err}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ledger_postings
		(id,transaction_id,description,currency,debit_total_minor,credit_total_minor)
		VALUES ($1,$2,$3,$4,$5,$6)`, envelope.ID, canonical.ID, posting.Description, posting.Currency, posting.DebitTotal, posting.CreditTotal); err != nil {
		return Result{}, err
	}
	for _, entry := range posting.Entries {
		command, err := tx.Exec(ctx, `INSERT INTO ledger_entries (posting_id,account_id,side,amount_minor,currency)
			SELECT $1,id,$2,$3,$4 FROM ledger_accounts WHERE code=$5 AND currency=$4`,
			envelope.ID, entry.Side, entry.AmountMinor, entry.Currency, entry.AccountCode)
		if err != nil {
			return Result{}, err
		}
		if command.RowsAffected() != 1 {
			return Result{}, &PermanentError{Err: fmt.Errorf("ledger account %s is not configured", entry.AccountCode)}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE transactions SET status='completed',updated_at=now() WHERE id=$1`, canonical.ID); err != nil {
		return Result{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE transaction_events SET status='processed',processed_at=now() WHERE event_id=$1`, envelope.ID); err != nil {
		return Result{}, err
	}
	after, _ := json.Marshal(map[string]any{"status": "completed", "posting_id": envelope.ID})
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (actor_type,actor_id,action,entity_type,entity_id,after_data)
		VALUES ('service','transaction-processor','transaction.completed','transaction',$1,$2)`, canonical.ID, after); err != nil {
		return Result{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return Result{PostingID: envelope.ID}, nil
}

func (s *PostgresStore) RecordFailure(ctx context.Context, envelope event.Envelope, payload []byte, failure error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO dead_letter_events(event_id,aggregate_id,topic,event_type,payload,error_message)
		VALUES ($1,$2,'transactions.dlq.v1',$3,$4,$5) ON CONFLICT(event_id) DO NOTHING`,
		envelope.ID, envelope.AggregateID, envelope.Type, payload, failure.Error()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO transaction_events(id,event_id,transaction_id,event_type,status,attempt_count,payload,error_message,processed_at)
		VALUES ($1,$1,$2,$3,'failed',1,$4,$5,now()) ON CONFLICT(event_id) DO UPDATE
		SET status='failed',error_message=EXCLUDED.error_message,processed_at=now(),attempt_count=transaction_events.attempt_count+1`,
		envelope.ID, envelope.AggregateID, envelope.Type, envelope.Data, failure.Error()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE transactions SET status='failed',failure_code='processing_failed',failure_message=$2,updated_at=now()
		WHERE id=$1 AND status IN ('pending','processing')`, envelope.AggregateID, failure.Error()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func loadTransactionForUpdate(ctx context.Context, tx pgx.Tx, id string) (domain.Transaction, error) {
	var item domain.Transaction
	err := tx.QueryRow(ctx, `SELECT id,idempotency_key,customer_id,product_id,original_transaction_id,type,status,
		amount_minor,currency,created_at,updated_at FROM transactions WHERE id=$1 FOR UPDATE`, id).Scan(
		&item.ID, &item.IdempotencyKey, &item.CustomerID, &item.ProductID, &item.OriginalTransactionID, &item.Type,
		&item.Status, &item.AmountMinor, &item.Currency, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}
