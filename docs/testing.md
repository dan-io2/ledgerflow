# Testing strategy

Unit tests cover validation, identical request replay, conflicting idempotency reuse, concurrent duplicates, refund behavior, HTTP errors, event schemas, posting construction, relay failures, and processor validation. The live integration test covers API acceptance, durable outbox/audit writes, Redpanda publication, consumer processing, balanced purchase/refund postings, replay deduplication, and concurrent refund limits.

The direct-store integration mode additionally verifies PostgreSQL rollback on foreign-key failure, outbox lease failure/reclaim, processor replay, persisted dead letters, and repository error branches. Phase 3 pytest cases cover CSV schema/type errors, bounded files, all eight reconciliation outcomes, duplicate hashes, concurrent imports, row quarantine, injected database rollback, deterministic reruns/reports, partial refund mismatch, and ledger immutability.

Tests use fixed values plus unique IDs and poll explicit database conditions with deadlines; sleeps are not correctness assertions.

## Executed Phase 2 results

Executed with Go 1.24 and `-race` on 2026-10-28:

| Package | Coverage |
|---|---:|
| `internal/transaction` | 83.6% |
| `internal/processor` | 70.8% |
| `internal/outbox` | 85.1% |
| `internal/ledger` | 96.0% |

These are actual package-specific profiles combining unit tests with PostgreSQL integration paths. The ordinary all-package unit profile is lower because command entrypoints and adapters are intentionally not padded with shallow tests.

The executed broker-interruption drill also passed: an API transaction committed while Redpanda was stopped remained pending with `published_at` unset; after Redpanda restarted, the relay published it, the processor completed it, and PostgreSQL contained exactly one posting.

```bash
go test -race ./...
docker compose up -d --build
docker compose --profile test run --rm integration-test
docker compose --profile test run --rm reconciliation-test
```

## Executed Phase 3 results

The Phase 3 release run on 2026-10-28 produced 19 passing tests and 74.54% coverage. The current Phase 4 run on 2026-10-29 adds two internal-service security tests: **21 passed** with **71.91%** branch-aware coverage across `ledgerflow_reconciliation`. The percentage declined because the new HTTP adapter is now included in the denominator; the configured 70% floor remains satisfied. Database-backed cases used PostgreSQL with all migrations and none were skipped.

## Phase 4 verification

The Phase 4 Go integration test exercises failed login, protected-route rejection, operator login, summary queries, live purchase completion, transaction search/detail, bounded settlement upload and duplicate import, reconciliation execution/results, investigation creation and note history, immutable balanced ledger drill-down, and denial of a read-only mutation. The browser test performs the primary operator workflow against the live Compose stack, including both a match and an amount mismatch.

Frontend component coverage is reported separately from backend correctness. It currently emphasizes login behavior, status rendering, and the API helper; workflow coverage comes from Playwright. Do not combine the JavaScript percentage with the branch-aware Python profile or package-specific Go profiles.

```bash
docker compose up -d --build
docker compose --profile test run --rm integration-test
docker compose --profile test build reconciliation-test
docker compose --profile test run --rm reconciliation-test
docker compose --profile test run --rm frontend-test
docker compose --profile test run --rm browser-test
docker build --target builder -t ledgerflow-frontend-build-check ./frontend
```

Executed on 2026-10-29:

| Verification | Actual result |
|---|---|
| `go test -race -coverprofile=coverage.out ./...` | Passed; **33.1%** aggregate statement coverage |
| `internal/operations` unit profile | **14.6%** statement coverage; live workflow behavior is primarily covered by integration/E2E |
| Compose Go integration | 2 passed, 1 optional direct-store case skipped because `DIRECT_STORE_TESTS` was not enabled |
| Python/pytest | **21 passed**, **71.91%** branch-aware coverage |
| Vitest | **3 passed**, **25.43%** aggregate statement coverage |
| Next.js production build | Passed; 9 routes generated/compiled |
| Playwright primary workflow | **1 passed** against the live Compose stack |
| In-app browser visual pass | Desktop 1280px and mobile 390px; no horizontal overflow and no console warnings/errors |

The low aggregate Go and frontend percentages are reported transparently: process entrypoints, SQL adapters, and whole dashboard pages are not padded with shallow unit tests. The financially critical Phase 2 package-specific profiles remain above the stated threshold (`transaction` 83.6%, `processor` 70.8%, `outbox` 85.1%, `ledger` 96.0%), while Phase 4 behavior is proven through live integration and browser workflows.
