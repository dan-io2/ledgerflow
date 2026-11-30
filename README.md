# LedgerFlow

LedgerFlow is an educational, real-time financial transaction and reconciliation platform for a synthetic digital marketplace. It is an independent portfolio project and is not affiliated with Sony or PlayStation.

The current milestone is **Phase 4: Operations API and dashboard**. It adds authenticated, role-aware operational workflows to the Phase 2 event/ledger path and Phase 3 reconciliation pipeline: live financial summaries, transaction and posting drill-down, bounded settlement uploads, reconciliation execution, append-only investigations, monitoring visibility, and a responsive Next.js dashboard.

## Why this project exists

Marketplace finance systems must accept customer requests quickly without losing financial events, process retries without charging twice, retain an auditable history, and reconcile internal records with external settlement data. LedgerFlow demonstrates those reliability concerns with synthetic data and a deliberately small, explainable architecture.

## Architecture

```mermaid
flowchart LR
    UI["Next.js operations dashboard"] --> API["Go transaction + operations API"]
    API --> DB[(PostgreSQL)]
    API --> OUTBOX["Transactional outbox"]
    OUTBOX --> RELAY["Go outbox relay"]
    RELAY --> RP["Redpanda topics"]
    RP --> PROC["Go transaction processor"]
    PROC --> DB
    API -->|"fixed-token internal calls"| RECON["Python reconciliation service"]
    CSV["Settlement CSV"] --> UI
    RECON --> DB
    DB --> ANALYTICS["Python analytics"]
    API --> PROM["Prometheus"]
    PROC --> PROM
    PROM --> GRAFANA["Grafana"]
```

The API, outbox, relay, Redpanda, processor, and ledger path are implemented. See [docs/architecture.md](docs/architecture.md) for boundaries and failure handling.

## Dashboard preview

![LedgerFlow operations overview](docs/screenshots/operations-overview.png)

The dashboard is responsive down to a narrow mobile viewport; the settlement workflow is shown in [desktop](docs/screenshots/reconciliation-workspace.png) and [mobile](docs/screenshots/reconciliation-mobile.png) captures. Screenshots contain synthetic local test data only.

## Repository layout

```text
cmd/api/                    Go API entrypoint
cmd/relay/                  Transactional-outbox publisher
cmd/processor/              Redpanda consumer and retry/DLQ loop
internal/config/            Environment configuration
internal/domain/            Financial domain types and validation
internal/httpapi/           REST transport and API errors
internal/event/             Versioned event envelope
internal/outbox/            Leased relay and PostgreSQL outbox store
internal/processor/         Idempotent transaction processor
internal/ledger/            Double-entry posting rules
internal/transaction/       Transaction use case and PostgreSQL repository
internal/operations/        Session auth, RBAC, operations queries, and workflow API
migrations/                 Forward-only transaction, ledger, reconciliation, and operations schema
integration/                Live API/PostgreSQL/Redpanda tests
reconciliation/             Python ingestion, matching, reporting, and pytest suite
frontend/                   Next.js, TypeScript, Tailwind, TanStack Query, Recharts, tests
data/                       Local generated settlement files (ignored except placeholder)
docs/                       Architecture, API, database, tests, runbook, ADRs
.github/workflows/          Continuous integration
```

## Run locally

Requirements: Docker Desktop with Compose v2. No local Go installation is required.

```bash
cp .env.example .env
docker compose up --build
```

Open `http://localhost:3000`. For local development, Compose bootstraps `operator@ledgerflow.test` with password `ledgerflow-demo-operator`; override both values in `.env` outside the demo environment. The dashboard uses an opaque HttpOnly session cookie, a per-session CSRF token for mutations, and same-origin API proxying. The public transaction API remains at `http://localhost:8080`.

The migration seeds two synthetic customers and two products. Create a transaction:

```bash
curl -i http://localhost:8080/api/v1/transactions \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: demo-checkout-001' \
  -d '{
    "customer_id":"00000000-0000-4000-8000-000000000001",
    "product_id":"10000000-0000-4000-8000-000000000001",
    "type":"game_purchase",
    "amount_minor":6999,
    "currency":"USD"
  }'
```

Reusing the same idempotency key and payload returns the original transaction with `200 OK`; reusing it with a different payload returns `409 Conflict`.

The relay publishes the committed outbox row to `transactions.v1`. The processor records a balanced posting and moves the transaction from `pending` to `completed`. For a 5999-minor-unit purchase it debits Settlement Receivable and credits Marketplace Revenue by 5999.

Create a partial refund after the purchase completes:

```bash
curl -i http://localhost:8080/api/v1/refunds \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: demo-refund-001' \
  -d '{
    "original_transaction_id":"<completed-purchase-id>",
    "amount_minor":2500,
    "currency":"USD"
  }'
```

The refund creates a new transaction and reversing posting: debit Marketplace Revenue, credit Settlement Receivable. Original ledger history is never edited.

Generate, ingest, reconcile, and report a provider file after transactions complete:

```bash
docker compose --profile tools run --rm reconciliation generate --output /data/settlement.csv --seed 42 --scenario matching --limit 100
docker compose --profile tools run --rm reconciliation ingest /data/settlement.csv
docker compose --profile tools run --rm reconciliation reconcile --batch-id <batch-uuid> --cutoff 2026-10-28
docker compose --profile tools run --rm reconciliation report --run-id <run-uuid> --format text
docker compose --profile tools run --rm reconciliation report --run-id <run-uuid> --format json
```

The CSV header is `settlement_id,transaction_id,transaction_type,amount_minor,currency,settlement_date,provider_reference`. Files are capped at 10 MiB; malformed rows are quarantined, while structural errors reject the batch. Re-importing identical bytes returns the original batch without duplicating records.

```bash
curl 'http://localhost:8080/api/v1/transactions?status=pending&limit=25&offset=0'
curl http://localhost:8080/api/v1/health
docker compose down
```

To erase the local development database, explicitly run `docker compose down --volumes`.

## Tests

With Go 1.24 installed:

```bash
go test -race -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

Or use the Debian Go image used for race-enabled container tests:

```bash
docker run --rm -v "$PWD:/src" -w /src golang:1.24 go test -race -coverprofile=coverage.out ./...
```

Run the live integration path after `docker compose up -d --build`:

```bash
docker compose --profile test run --rm integration-test
docker compose --profile test run --rm reconciliation-test
docker compose --profile test run --rm frontend-test
docker compose --profile test run --rm browser-test
```

The latest executed race-enabled package coverage is documented in [docs/testing.md](docs/testing.md). Coverage profiles are generated artifacts and are ignored by Git.

## Delivery plan

The scoped 10–14 day MVP and deferred work are in [docs/implementation-plan.md](docs/implementation-plan.md). API details are in [docs/api.md](docs/api.md), and operational triage is in [docs/runbook.md](docs/runbook.md).

## Engineering tradeoffs

- Financial values are integer minor units, preventing binary floating-point errors.
- The API commits a transaction, audit row, and outbox row atomically. Broker publication is deferred to an independently retryable relay.
- The relay can publish an event more than once if it crashes after broker acknowledgment. The processor uses the outbox event ID and a unique posting per transaction to make replay harmless.
- Refund reservations lock the original purchase and count pending, processing, and completed refunds, preventing concurrent over-refunds.
- Operations access uses bcrypt credentials, server-side opaque sessions, CSRF protection, `operator` and `read_only` roles, and actor-linked audit records for privileged mutations. SSO, MFA, rate limiting, and centralized session revocation remain production hardening work.
- This design supports auditability and segregation-of-duties practices seen in SOX-controlled environments; it does not claim SOX compliance or certification.

## Known limitations and next phase

- Authentication is suitable for a local demo, not an internet-facing identity perimeter: there is no SSO/MFA, login rate limiting, password reset, or session administration UI.
- The monitoring view uses database-derived operational signals. Redpanda consumer lag and independent service probes are shown as unavailable until collectors exist.
- The dashboard currently formats all demo money as USD-oriented currency; the ledger schema retains currency fields, but FX accounting is not implemented.
- Frontend unit coverage is intentionally small; the primary cross-service behavior is covered by live Go integration and Playwright workflow tests.
- Settlement uploads are CSV only and capped at 10 MiB; object storage, malware scanning, and external provider APIs are out of scope.

The recommended next milestone is **Phase 5: observability and production hardening**—Prometheus metrics, supported Redpanda lag collection, Grafana/alerts, structured security events, SSO/MFA integration points, login throttling, secrets management, and a measured load/failure test.
