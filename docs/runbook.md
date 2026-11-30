# Operational runbook

## Start and sign in

```bash
cp .env.example .env
docker compose up -d --build
docker compose ps
```

Open `http://localhost:3000`. The local Compose defaults are `operator@ledgerflow.test` / `ledgerflow-demo-operator`; change them in `.env` for any shared environment. Do not expose the Python reconciliation service or PostgreSQL ports publicly. A `read_only` account can investigate data but cannot upload, execute reconciliation, or change investigations.

## Failed transaction

1. Search structured logs by transaction ID and note the final error code, attempt count, and service.
2. Inspect the transaction state, ordered `transaction_events`, audit rows, and whether a ledger posting exists.
3. If no posting exists and the error is transient, verify the event remains retryable. Never manually insert ledger entries.
4. If retries are exhausted, inspect the dead-letter payload and original outbox event before approving replay.
5. If a posting exists, treat a repeated event as an idempotency investigation; do not replay it blindly.

## Stalled consumer

1. Check API, database, broker, and processor health independently.
2. Compare unpublished outbox count, oldest outbox age, consumer lag, throughput, and error rate.
3. Determine whether the relay is not publishing or the processor is not consuming.
4. Inspect database pool exhaustion, lock waits, disk usage, broker reachability, and recent deploy/config changes.
5. Restart only after preserving logs and understanding whether leases safely expire. Confirm backlog drains without duplicate postings.

Useful queries:

```sql
SELECT count(*), min(created_at) FROM outbox_events WHERE published_at IS NULL;
SELECT status, count(*) FROM transaction_events GROUP BY status;
SELECT * FROM dead_letter_events ORDER BY failed_at DESC LIMIT 20;
```

## Broker interruption

1. Confirm committed API transactions still have an outbox row and `published_at IS NULL`.
2. Inspect `attempt_count`, `last_error`, `next_attempt_at`, and whether an unexpired relay lease exists.
3. Restore Redpanda and verify `rpk cluster info -X brokers=redpanda:9092` succeeds.
4. Let the lease/backoff expire; do not manually mark rows published.
5. Confirm the row receives `published_at`, the transaction completes, and exactly one posting exists. Duplicate publication during recovery is expected and safe.

## Dead-letter event

1. Compare `dead_letter_events.event_id` with `transaction_events.event_id` and the DLQ topic payload.
2. Classify schema/business errors separately from exhausted infrastructure retries.
3. Correct the underlying data/configuration before replay. Reuse the same event ID so processor deduplication remains effective.
4. Never delete or edit an existing posting to make replay succeed.

## Reconciliation discrepancy

1. Identify the settlement batch by content hash and provider record ID.
2. Confirm schema validation and minor-unit/currency normalization.
3. Compare provider amount/type with the internal transaction and its original purchase for refunds.
4. Check whether the transaction was pending at settlement cutoff or is truly absent.
5. Record the disposition. Corrections use new audit records and reversing postings; historical ledger rows are not changed.

Dashboard workflow: upload the provider CSV on **Reconciliation**, select the resulting batch and cutoff, run reconciliation, filter non-matches, then open a case under **Investigations**. Move the case to `in_review` or `resolved` with a new note. Prior notes and reconciliation results remain immutable.

If upload fails, check the 10 MiB cap, `.csv` extension, required header, and reconciliation-service health. Repeating identical bytes is safe and returns the original batch. If execution fails after upload, no partial reconciliation run is committed; correct the dependency and retry as a new run.

Run the workflow:

```bash
docker compose --profile tools run --rm reconciliation generate --output /data/provider.csv --seed 42 --scenario mixed --limit 100
docker compose --profile tools run --rm reconciliation ingest /data/provider.csv
docker compose --profile tools run --rm reconciliation reconcile --batch-id <batch-id> --cutoff 2026-10-28
docker compose --profile tools run --rm reconciliation report --run-id <run-id> --format json
```

For a failed batch, inspect `settlement_ingestion_errors` and the batch `metadata.failure_code`; fix the source and produce different file bytes rather than editing stored rows. `completed_with_errors` means valid rows were committed and invalid rows quarantined. A repeat hash is a safe no-op. Rerunning reconciliation intentionally creates a new run so historical reports remain reproducible. If a run fails, its transaction rolls back and no partial run/results remain.

Useful queries:

```sql
SELECT id,file_name,status,record_count,error_count,file_sha256 FROM settlement_batches ORDER BY imported_at DESC LIMIT 20;
SELECT error_code,count(*) FROM settlement_ingestion_errors WHERE batch_id='<batch-id>' GROUP BY error_code;
SELECT classification,count(*),sum(discrepancy_minor) FROM reconciliation_results WHERE run_id='<run-id>' GROUP BY classification;
```

## Useful local commands

```bash
docker compose ps
docker compose logs api relay processor redpanda postgres migrate topic-init
docker compose logs frontend reconciliation-service
docker compose exec redpanda rpk topic list -X brokers=redpanda:9092
curl -fsS http://localhost:8080/api/v1/health
docker compose --profile test run --rm reconciliation-test
docker compose --profile test run --rm frontend-test
docker compose --profile test run --rm browser-test
```

The Monitoring page reports database-derived backlog and failure counts. Broker consumer lag is labeled unavailable until Phase 5 introduces a supported lag collector; absence of that metric must not be interpreted as zero lag.

## Session and access incident

1. Disable the user (`operations_users.active=false`) and delete their rows from `operations_sessions` to revoke active sessions.
2. Preserve relevant `audit_logs`, investigation notes, reverse-proxy logs, and database logs.
3. Rotate `RECONCILIATION_SERVICE_TOKEN` in both API and Python service environments if internal-service access is suspected.
4. Restart affected services after rotation and verify read-only and operator permissions independently.
5. Never store real provider/customer data in this synthetic demo environment.
