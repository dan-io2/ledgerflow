# Database design

PostgreSQL is the source of truth. `transactions` stores the lifecycle aggregate; `transaction_events` retains processing attempts; `ledger_postings` groups immutable debit/credit `ledger_entries`; and `outbox_events` bridges database commits to asynchronous publication.

Amounts use signed meaning through `side` plus positive `BIGINT` minor units. A $59.99 amount is stored as `5999`, never a floating-point value. Currency is an uppercase three-letter code. Posting rows declare equal debit and credit totals, processor code validates entries, and a deferred database trigger independently checks entry count, currency, and sums at commit.

For a USD purchase, LedgerFlow assumes the provider owes the marketplace funds but has not yet settled cash:

| Account | Debit | Credit |
|---|---:|---:|
| Settlement Receivable (asset) | 5999 | 0 |
| Marketplace Revenue (revenue) | 0 | 5999 |

A refund reverses that recognition: debit Marketplace Revenue and credit Settlement Receivable. Provider fees, taxes, cash settlement, and deferred subscription revenue are deferred accounting scenarios, not silently approximated.

Refunds reference the original purchase and create a new reversing posting. Historical entries are protected by update/delete rejection triggers. Uniqueness on event IDs, transaction idempotency keys, and posting transaction IDs prevents duplicate processing. Partial-refund limits use an original-purchase row lock because the aggregate limit spans multiple refund rows.

Outbox rows use expiring `claimed_by`/`claimed_until` leases plus `FOR UPDATE SKIP LOCKED`, allowing concurrent relay instances. A row is marked published only after Redpanda acknowledges it. Failed attempts retain an error and delayed next-attempt timestamp.

Settlement files are keyed by SHA-256 content digest, making repeated imports deterministic even if the file is renamed. `settlement_batches` stores file metadata and terminal status; `settlement_records` stores validated provider rows; `settlement_ingestion_errors` quarantines invalid rows. Duplicate settlement IDs or provider references remain observable and are marked on the later row rather than silently discarded.

`reconciliation_runs` is an immutable execution header with an explicit cutoff and persisted summary. `reconciliation_results` stores one classified comparison per input record/error plus a `MISSING_SETTLEMENT` result for each eligible internal posting absent from the batch. Partial refunds remain separate transaction/posting records and are compared to their provider refund rows; mismatched type or amount is `REFUND_MISMATCH`. Database checks constrain statuses, positive minor-unit amounts, three-letter currencies, foreign keys, and the allowed classification vocabulary. Migration `000004_reconciliation` renames the unused prototype result table to `reconciliation_results_legacy`, preserving any old rows.

The initial migration includes synthetic demo identities only. They use the reserved `.test` email domain and fixed UUIDs so API examples and tests remain deterministic.

Migration `000005_operations` adds `operations_users`, hashed `operations_sessions`, `investigations`, and append-only `investigation_notes`. User emails are case-insensitively unique and roles are constrained to `operator` or `read_only`. Each discrepancy can have at most one investigation; status is constrained to `open`, `in_review`, or `resolved`, and resolving records a timestamp. Notes are never updated in place. Existing `audit_logs` rows link privileged operations to the authenticated user through structured metadata without changing the immutable ledger or reconciliation snapshots.
