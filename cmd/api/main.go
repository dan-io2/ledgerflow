package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/ledgerflow/internal/config"
	"github.com/example/ledgerflow/internal/httpapi"
	"github.com/example/ledgerflow/internal/operations"
	transactionservice "github.com/example/ledgerflow/internal/transaction"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := checkHealth(); err != nil {
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer pool.Close()

	service := transactionservice.NewService(transactionservice.NewPostgresRepository(pool))
	if err := operations.BootstrapDemoUser(ctx, pool, cfg.DemoOperatorEmail, "Demo Operator", cfg.DemoOperatorPassword, "operator"); err != nil {
		return fmt.Errorf("bootstrap demo operator: %w", err)
	}
	transactionHandler := httpapi.NewHandler(service)
	operationsHandler := operations.NewHandler(pool, operations.NewReconciliationClient(cfg.ReconciliationServiceURL, cfg.ReconciliationServiceToken), cfg.SecureCookies)
	routes := http.NewServeMux()
	routes.Handle("/api/v1/auth/", operationsHandler)
	routes.Handle("/api/v1/ops/", operationsHandler)
	routes.Handle("/", transactionHandler)
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           routes,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		slog.Info("api listening", "port", cfg.Port)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func checkHealth() error {
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get("http://127.0.0.1:8080/api/v1/health")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", response.Status)
	}
	return nil
}
