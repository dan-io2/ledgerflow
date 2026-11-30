# Architecture

## Goals

LedgerFlow favors financial correctness, auditability, deterministic retries, and operability over maximum throughput. PostgreSQL is the system of record. Redpanda transports events but is never the sole record that a transaction must be processed.

## Component boundaries

1. **Transaction API (Go):** validates requests, enforces an idempotency contract, stores pending transactions, and atomically appends outbox and audit records.
2. **Outbox relay (Go):** leases unpublished rows with `SKIP LOCKED`, publishes versioned envelopes to Redpanda, and marks them published only after acknowledgment. A crash may cause duplicate publication, so consumers remain idempotent.
3. **Transaction processor (Go):** consumes `transactions.v1`, locks the transaction, validates state transitions, creates a balanced posting, and records the outcome atomically. Three bounded in-process attempts precede `transactions.dlq.v1` and a persisted dead-letter record.
4. **Reconciliation service (Python):** streams bounded CSV input, validates rows, hashes files, safely reprocesses imports, matches only cutoff-eligible posted transactions, and persists immutable run snapshots and reports.
5. **Operations API (Go):** authenticates server-side sessions, enforces operator/read-only roles and CSRF, serves financial queries, records privileged actions, and delegates ingestion/reconciliation to the Python service over a fixed-token internal interface.
6. **Dashboard (Next.js):** proxies same-origin `/api` calls to Go, renders real database-backed metrics and details with TanStack Query and Recharts, and provides accessible loading, empty, and error states.
7. **Observability (Phase 5):** Prometheus metrics and alerting remain future work; Phase 4 reports database-backed backlog and failure indicators and labels unavailable broker lag honestly.

## Transaction flow

```mermaid
sequenceDiagram
    participant Client
    participant API
    participant DB as PostgreSQL
    participant Relay
    participant Broker as Redpanda
    participant Processor

    Client->>API: POST transaction + Idempotency-Key
    API->>DB: BEGIN
    API->>DB: Insert transaction, audit row, outbox row
    API->>DB: COMMIT
    API-->>Client: 201 pending
    Relay->>DB: Lease unpublished outbox rows
    Relay->>Broker: Publish transaction.created
    Broker->>Processor: Deliver event (at least once)
    Processor->>DB: Lock and post balanced ledger entries
    Processor-->>Broker: Acknowledge after commit
```

The envelope contains `spec_version`, outbox event `id`, `type`, `aggregate_id`, `occurred_at`, and `data`. The outbox ID is also the processor deduplication key and posting ID. Kafka offsets are committed only after a database commit or acknowledged dead-letter publication.

## Failure cases

- **Client retry:** the unique idempotency key returns the original response. A changed payload is rejected.
- **API crash before commit:** no transaction or event exists; the client safely retries.
- **API crash after commit before response:** retry finds and returns the committed transaction.
- **Relay crash after publish:** the event may be published twice. The processor deduplicates by event/aggregate identity.
- **Processor crash before commit:** broker redelivery repeats work without a partial ledger posting.
- **Processor crash after commit before acknowledgement:** the idempotency record makes redelivery a no-op.
- **Poison event:** bounded retries end in a dead-letter topic with an operator-visible failure record.
- **Concurrent refund:** row locking and a refundable-amount check prevent aggregate refunds from exceeding the original completed purchase.
- **Broker unavailable:** the API commit remains durable; relay publication fails without setting `published_at`, stores the error/backoff, and retries after Redpanda recovers.

## Topics

- `transactions.v1`: versioned purchase and refund creation events; three local partitions.
- `transactions.dlq.v1`: original payloads that fail schema/business validation or exhaust transient retries. Operators inspect before any replay.

Delivery is explicitly at least once. No component claims exactly-once transport.

## Settlement and reconciliation flow

```mermaid
sequenceDiagram
    participant Operator
    participant Python as Python CLI
    participant DB as PostgreSQL
    Operator->>Python: ingest provider.csv
    Python->>Python: size/header/row validation + SHA-256
    Python->>DB: atomic batch, valid rows, quarantined errors
    Operator->>Python: reconcile batch + cutoff
    Python->>DB: read completed posted transactions at cutoff
    Python->>DB: atomic immutable run + classified results
    Operator->>Python: report run as text or JSON
```

A structural file error creates a failed batch with no records. A row error creates an ingestion error while valid rows commit in the same transaction (`completed_with_errors`). Concurrent identical imports converge on the unique content hash. Every reconciliation rerun creates a new historical run; no prior result is overwritten. Only external rows with `settlement_date <= cutoff` and internal transactions with a completed posting whose `posted_at::date <= cutoff` participate.

Classifications are `MATCHED`, `MISSING_INTERNAL`, `MISSING_SETTLEMENT`, `AMOUNT_MISMATCH`, `CURRENCY_MISMATCH`, `DUPLICATE_SETTLEMENT`, `INVALID_RECORD`, and `REFUND_MISMATCH`. Reconciliation never updates the transaction or ledger tables.

## Security and auditability

All SQL values are parameterized. Secrets are environment supplied and `.env` is ignored. Operations passwords are bcrypt hashes; opaque session and CSRF tokens are stored only as SHA-256 hashes. The browser receives an HttpOnly, SameSite=Strict session cookie, while mutations additionally require the CSRF header. `read_only` users cannot upload, execute, or modify investigations. Privileged operations append actor-linked audit rows and never overwrite financial history.

The Go API does not execute Python or shell commands. It sends bounded payloads to a private FastAPI service using a fixed service token. The Python service streams at most 10 MiB to a private temporary file, validates extension/content through the existing parser, and deletes the temporary file after ingestion. Production deployment still needs TLS, a secret manager, login throttling/MFA or SSO, centralized session revocation, least-privilege database roles, and immutable external audit retention.
