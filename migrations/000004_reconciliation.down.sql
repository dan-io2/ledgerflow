DROP TABLE IF EXISTS reconciliation_results;
DROP TABLE IF EXISTS reconciliation_runs;
DROP TABLE IF EXISTS settlement_ingestion_errors;
DROP TABLE IF EXISTS settlement_records;
ALTER TABLE reconciliation_results_legacy RENAME TO reconciliation_results;
ALTER TABLE settlement_batches
    DROP COLUMN metadata,
    DROP COLUMN completed_at,
    DROP COLUMN error_count,
    DROP COLUMN file_size_bytes,
    DROP CONSTRAINT settlement_batches_status_check,
    ADD CONSTRAINT settlement_batches_status_check CHECK (status IN ('processing', 'completed', 'failed'));
