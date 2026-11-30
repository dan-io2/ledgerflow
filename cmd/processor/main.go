package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/ledgerflow/internal/broker"
	"github.com/example/ledgerflow/internal/event"
	"github.com/example/ledgerflow/internal/processor"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
)

const deadLetterTopic = "transactions.dlq.v1"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("processor stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	databaseURL := os.Getenv("DATABASE_URL")
	brokers := broker.ParseBrokers(os.Getenv("KAFKA_BROKERS"))
	if databaseURL == "" || len(brokers) == 0 {
		return fmt.Errorf("DATABASE_URL and KAFKA_BROKERS are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	handler := processor.NewHandler(processor.NewPostgresStore(pool))
	consumer, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ClientID("ledgerflow-processor"),
		kgo.ConsumerGroup("ledgerflow-transaction-processor-v1"), kgo.ConsumeTopics("transactions.v1"),
		kgo.DisableAutoCommit(), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		return err
	}
	defer consumer.Close()
	dlq, err := broker.NewPublisher(brokers, "ledgerflow-dead-letter-publisher")
	if err != nil {
		return err
	}
	defer dlq.Close()

	for ctx.Err() == nil {
		fetches := consumer.PollFetches(ctx)
		if err := fetches.Err(); err != nil {
			if ctx.Err() != nil {
				break
			}
			slog.Warn("consumer poll failed", "error", err)
			continue
		}
		fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
			for _, record := range partition.Records {
				if err := processRecord(ctx, handler, dlq, record); err != nil {
					slog.Error("event not committed", "error", err, "topic", record.Topic, "partition", record.Partition, "offset", record.Offset)
					break // Never commit a later offset from the same partition.
				}
				if err := consumer.CommitRecords(ctx, record); err != nil {
					slog.Error("offset commit failed", "error", err)
					break
				}
			}
		})
	}
	return nil
}

func processRecord(ctx context.Context, handler *processor.Handler, dlq *broker.Publisher, record *kgo.Record) error {
	var lastErr error
	var lastEnvelope event.Envelope
	for attempt := 1; attempt <= 3; attempt++ {
		envelope, result, err := handler.Handle(ctx, record.Value)
		lastEnvelope = envelope
		if err == nil {
			slog.Info("transaction event processed", "event_id", envelope.ID, "duplicate", result.Duplicate, "posting_id", result.PostingID)
			return nil
		}
		lastErr = err
		if processor.IsPermanent(err) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 100 * time.Millisecond):
		}
	}
	if lastEnvelope.ID != "" {
		if err := handler.RecordFailure(context.WithoutCancel(ctx), lastEnvelope, record.Value, lastErr); err != nil {
			slog.Error("failed to persist dead letter", "event_id", lastEnvelope.ID, "error", err)
		}
	}
	if err := dlq.Publish(ctx, deadLetterTopic, lastEnvelope.ID, record.Value); err != nil {
		return fmt.Errorf("publish dead letter: %w", err)
	}
	slog.Error("transaction event dead-lettered", "event_id", lastEnvelope.ID, "error", lastErr)
	return nil
}
