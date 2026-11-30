package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound             = errors.New("transaction not found")
	ErrIdempotencyConflict  = errors.New("idempotency key already used with different request")
	ErrOriginalNotCompleted = errors.New("original transaction is not completed")
	ErrRefundExceedsAmount  = errors.New("refund exceeds remaining refundable amount")
	ErrCurrencyMismatch     = errors.New("refund currency does not match original transaction")
)

type Transaction struct {
	ID                    string    `json:"id"`
	IdempotencyKey        string    `json:"-"`
	CustomerID            string    `json:"customer_id"`
	ProductID             *string   `json:"product_id,omitempty"`
	OriginalTransactionID *string   `json:"original_transaction_id,omitempty"`
	Type                  string    `json:"type"`
	Status                string    `json:"status"`
	AmountMinor           int64     `json:"amount_minor"`
	Currency              string    `json:"currency"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

type CreateTransaction struct {
	IdempotencyKey string  `json:"-"`
	CustomerID     string  `json:"customer_id"`
	ProductID      *string `json:"product_id,omitempty"`
	Type           string  `json:"type"`
	AmountMinor    int64   `json:"amount_minor"`
	Currency       string  `json:"currency"`
}

type CreateRefund struct {
	IdempotencyKey        string `json:"-"`
	OriginalTransactionID string `json:"original_transaction_id"`
	AmountMinor           int64  `json:"amount_minor"`
	Currency              string `json:"currency"`
}

func (c *CreateRefund) Normalize() {
	c.IdempotencyKey = strings.TrimSpace(c.IdempotencyKey)
	c.OriginalTransactionID = strings.TrimSpace(c.OriginalTransactionID)
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
}

func (c CreateRefund) Validate() map[string]string {
	errs := make(map[string]string)
	if c.IdempotencyKey == "" {
		errs["Idempotency-Key"] = "header is required"
	}
	if c.OriginalTransactionID == "" {
		errs["original_transaction_id"] = "is required"
	}
	if c.AmountMinor <= 0 {
		errs["amount_minor"] = "must be greater than zero"
	}
	if len(c.Currency) != 3 {
		errs["currency"] = "must be a three-letter ISO currency code"
	}
	return errs
}

func (c *CreateTransaction) Normalize() {
	c.IdempotencyKey = strings.TrimSpace(c.IdempotencyKey)
	c.CustomerID = strings.TrimSpace(c.CustomerID)
	c.Type = strings.ToLower(strings.TrimSpace(c.Type))
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
}

func (c CreateTransaction) Validate() map[string]string {
	errs := make(map[string]string)
	if c.IdempotencyKey == "" {
		errs["Idempotency-Key"] = "header is required"
	}
	if c.CustomerID == "" {
		errs["customer_id"] = "is required"
	}
	if c.AmountMinor <= 0 {
		errs["amount_minor"] = "must be greater than zero"
	}
	if len(c.Currency) != 3 {
		errs["currency"] = "must be a three-letter ISO currency code"
	}
	validType := c.Type == "game_purchase" || c.Type == "subscription_purchase" || c.Type == "subscription_renewal"
	if !validType {
		errs["type"] = "must be game_purchase, subscription_purchase, or subscription_renewal"
	}
	return errs
}

type ListFilter struct {
	Status string
	Type   string
	Limit  int
	Offset int
}

type TransactionPage struct {
	Items  []Transaction `json:"items"`
	Limit  int           `json:"limit"`
	Offset int           `json:"offset"`
	Total  int           `json:"total"`
}
