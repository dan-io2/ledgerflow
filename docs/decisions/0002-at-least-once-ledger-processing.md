# ADR 0002: At-least-once delivery with idempotent ledger posting

- Status: Accepted
- Date: 2026-10-28

## Decision

Use Redpanda with at-least-once delivery. Wrap every outbox record in a versioned envelope whose event ID is the outbox UUID. The processor stores that ID uniquely in `transaction_events`, permits only one `ledger_postings` row per transaction, and commits the posting, transaction state, event result, and audit row atomically.

Ledger postings declare equal debit/credit totals. Processor validation and a deferred PostgreSQL constraint trigger both verify the underlying entries. Posted rows are immutable; corrections use new reversing transactions.

## Rationale

A relay can crash after Redpanda acknowledges publication but before PostgreSQL records `published_at`. Retrying that row is safer than losing the event. Kafka offset commits alone cannot protect database writes from this crash window, so financial idempotency belongs in PostgreSQL.

## Consequences

Duplicate broker records are normal and observable. Consumers must retain stable event IDs during replay. A poison record is attempted three times per delivery, persisted for investigation when possible, published to `transactions.dlq.v1`, and only then acknowledged. Operators must not create a new event ID when replaying an already-posted transaction.
