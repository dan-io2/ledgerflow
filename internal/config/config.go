package config

import (
	"fmt"
	"os"
)

type Config struct {
	DatabaseURL                string
	Port                       string
	LogLevel                   string
	ReconciliationServiceURL   string
	ReconciliationServiceToken string
	DemoOperatorEmail          string
	DemoOperatorPassword       string
	SecureCookies              bool
}

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:                os.Getenv("DATABASE_URL"),
		Port:                       envOrDefault("API_PORT", "8080"),
		LogLevel:                   envOrDefault("LOG_LEVEL", "info"),
		ReconciliationServiceURL:   envOrDefault("RECONCILIATION_SERVICE_URL", "http://reconciliation-service:8090"),
		ReconciliationServiceToken: os.Getenv("RECONCILIATION_SERVICE_TOKEN"),
		DemoOperatorEmail:          os.Getenv("DEMO_OPERATOR_EMAIL"),
		DemoOperatorPassword:       os.Getenv("DEMO_OPERATOR_PASSWORD"),
		SecureCookies:              os.Getenv("SECURE_COOKIES") == "true",
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
