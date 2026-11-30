# Implementation plan

## 10–14 day MVP

The MVP proves one complete financial path: accept a synthetic purchase, reliably publish it, post a balanced ledger entry exactly once, ingest a provider settlement CSV, reconcile it, and expose real results in a small operations UI.

| Day | Deliverable | Proof |
|---|---|---|
| 1–2 | Foundation: schema, API, idempotency, outbox, tests | Docker startup; API/unit tests |
| 3–4 | Redpanda, outbox relay, processor state machine | broker integration test; duplicate event test |
| 5–6 | Double-entry purchase/refund posting | balance invariant and concurrent refund tests |
| 7–8 | Python CSV import and reconciliation | pytest cases for malformed, duplicate, missing, and mismatched records |
| 9–10 | Minimal Next.js operations views | real transaction/reconciliation data visible |
| 11 | Prometheus metrics and health/readiness | dashboard and failure drill |
| 12 | End-to-end tests, CI hardening, docs | clean environment run |
| 13–14 | Buffer, accessibility, demo script, measured benchmark | reproducible portfolio walkthrough |

## MVP scope

- Purchases and full/partial refunds in USD
- API request validation, filtering, pagination, consistent errors
- Transactional outbox and at-least-once consumer with idempotency
- Double-entry ledger with enforced balance in the posting code path
- One documented provider CSV schema and safe file reprocessing
- Exact/duplicate/missing/amount mismatch reconciliation results
- Overview, transactions, and reconciliation UI pages backed by real data
- JSON logs, service/database health, core Prometheus metrics
- Unit, integration, and one end-to-end happy-path test

## Deferred after MVP

- Subscription renewal scheduler and multiple currencies
- Statistical anomaly detection; rules and reliable metrics come first
- Dead-letter replay UI, advanced queue-lag dashboards, and alert delivery
- Fine-grained permissions, SSO, MFA, login throttling, and centralized session administration
- AWS deployment, autoscaling, managed Kafka, and paid infrastructure
- Chargebacks, tax, fees, FX conversion, payout accounting, and provider API integration
- Large-scale performance tuning beyond measured local benchmarks

## Most important risks

1. **Ledger correctness:** an unbalanced or duplicated posting destroys trust. Centralize posting, store immutable entries, test balance and reversal invariants, and commit state plus posting atomically.
2. **Exactly-once misconception:** broker delivery is at least once. Combine an outbox with consumer idempotency rather than claiming end-to-end exactly-once delivery.
3. **Refund races:** two valid-looking concurrent refunds can over-refund. Lock the original transaction and compute prior completed refunds inside the same database transaction.
4. **MVP sprawl:** dashboard polish and ML can consume time without proving the financial path. Treat the end-to-end purchase and reconciliation path as the release gate.
5. **Local operational weight:** PostgreSQL, Redpanda, Prometheus, Grafana, Go, Python, and Next.js strain laptops. Use Compose profiles and keep observability optional during core development.
6. **Schema evolution:** financial records are difficult to rewrite. Use forward migrations, explicit state machines, and append-only corrections from the beginning.

## Milestones and exit criteria

- **Phase 1 — Foundation (complete):** API, migration, outbox insert, tests, Compose, and core docs run together.
- **Phase 2 — Processing (complete):** Redpanda, leased relay, replay-safe consumer, dead letters, immutable balanced postings, and partial refunds run through Compose and integration tests.
- **Phase 3 — Reconciliation (complete):** Python 3.12 CSV import, deterministic generation, safe concurrent reprocessing, cutoff matching, refund/duplicate/error classifications, immutable reports, Compose integration, and measured pytest coverage.
- **Phase 4 — Operations (complete):** authenticated Go operations API, operator/read-only roles, secure CSV bridge, live responsive dashboard, reconciliation investigations, Compose deployment, and automated operator workflow.
- **Phase 5 — Operations:** metrics, dashboards, alerts, and a measured load test have reproducible instructions.
- **Phase 6 — Polish:** clean clone demo, screenshots, architecture review, security review, and deployment-cost options.
