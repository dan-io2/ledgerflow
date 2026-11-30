DROP TABLE IF EXISTS outbox_events, audit_logs, reconciliation_results, settlement_batches,
    ledger_entries, ledger_postings, ledger_accounts, transaction_events, transactions,
    products, customers CASCADE;
DROP TYPE IF EXISTS ledger_side, event_status, transaction_status, transaction_type;
