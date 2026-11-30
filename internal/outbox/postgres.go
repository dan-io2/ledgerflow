package outbox

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

func (s *PostgresStore) Claim(ctx context.Context, workerID string, limit int, lease time.Duration) ([]Message, error) {
	rows, err := s.pool.Query(ctx, `WITH candidates AS (
		SELECT id FROM outbox_events
		WHERE published_at IS NULL AND next_attempt_at <= now()
		  AND (claimed_until IS NULL OR claimed_until < now())
		ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT $1
	) UPDATE outbox_events o SET claimed_by=$2, claimed_until=now()+$3::interval, attempt_count=o.attempt_count+1
	FROM candidates c WHERE o.id=c.id
	RETURNING o.id,o.aggregate_id,o.topic,o.event_type,o.payload,o.created_at`, limit, workerID, lease.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.ID, &message.AggregateID, &message.Topic, &message.EventType, &message.Payload, &message.CreatedAt); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

func (s *PostgresStore) MarkPublished(ctx context.Context, workerID, eventID string) error {
	command, err := s.pool.Exec(ctx, `UPDATE outbox_events SET published_at=now(),claimed_by=NULL,claimed_until=NULL,last_error=NULL
		WHERE id=$1 AND claimed_by=$2 AND published_at IS NULL`, eventID, workerID)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return errors.New("outbox lease lost before publish confirmation")
	}
	return nil
}

func (s *PostgresStore) MarkFailed(ctx context.Context, workerID, eventID string, publishError error) error {
	command, err := s.pool.Exec(ctx, `UPDATE outbox_events SET claimed_by=NULL,claimed_until=NULL,last_error=$3,
		next_attempt_at=now()+(LEAST(attempt_count,6)*interval '1 second')
		WHERE id=$1 AND claimed_by=$2 AND published_at IS NULL`, eventID, workerID, publishError.Error())
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return nil
}
