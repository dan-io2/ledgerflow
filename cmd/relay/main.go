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
	"github.com/example/ledgerflow/internal/outbox"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("relay stopped", "error", err)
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
	publisher, err := broker.NewPublisher(brokers, "ledgerflow-outbox-relay")
	if err != nil {
		return err
	}
	defer publisher.Close()
	workerID, _ := os.Hostname()
	relay := outbox.NewRelay(outbox.NewPostgresStore(pool), publisher, workerID, 50, 30*time.Second)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		published, err := relay.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Warn("relay iteration failed", "error", err)
		}
		if published > 0 {
			slog.Info("outbox events published", "count", published)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
