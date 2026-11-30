ALTER TABLE settlement_batches DROP CONSTRAINT settlement_batches_status_check;
ALTER TABLE settlement_batches
    ADD CONSTRAINT settlement_batches_status_check
    CHECK (status IN ('processing', 'completed', 'completed_with_errors', 'failed')),
    ADD COLUMN file_size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (file_size_bytes >= 0),
    ADD COLUMN error_count INTEGER NOT NULL DEFAULT 0 CHECK (error_count >= 0),
    ADD COLUMN completed_at TIMESTAMPTZ,
    ADD COLUMN metadata JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE reconciliation_results RENAME TO reconciliation_results_legacy;

CREATE TABLE settlement_records (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES settlement_batches(id),
    row_number INTEGER NOT NULL CHECK (row_number >= 2),
    settlement_id TEXT NOT NULL,
    transaction_id UUID NOT NULL,
    transaction_type transaction_type NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    settlement_date DATE NOT NULL,
    provider_reference TEXT NOT NULL,
    is_duplicate BOOLEAN NOT NULL DEFAULT false,
    raw_data JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (batch_id, row_number)
);
CREATE INDEX idx_settlement_records_batch ON settlement_records(batch_id, row_number);
CREATE INDEX idx_settlement_records_transaction ON settlement_records(transaction_id);
CREATE INDEX idx_settlement_records_cutoff ON settlement_records(settlement_date, batch_id);

CREATE TABLE settlement_ingestion_errors (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES settlement_batches(id),
    row_number INTEGER,
    error_code TEXT NOT NULL,
    field_name TEXT,
    message TEXT NOT NULL,
    raw_data JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_settlement_errors_batch ON settlement_ingestion_errors(batch_id, row_number);

CREATE TABLE reconciliation_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES settlement_batches(id),
    cutoff_date DATE NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message TEXT
);
CREATE INDEX idx_reconciliation_runs_batch ON reconciliation_runs(batch_id, started_at DESC);

CREATE TABLE reconciliation_results (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id UUID NOT NULL REFERENCES reconciliation_runs(id),
    settlement_record_id UUID REFERENCES settlement_records(id),
    ingestion_error_id UUID REFERENCES settlement_ingestion_errors(id),
    transaction_id UUID REFERENCES transactions(id),
    classification TEXT NOT NULL CHECK (classification IN (
        'MATCHED', 'MISSING_INTERNAL', 'MISSING_SETTLEMENT', 'AMOUNT_MISMATCH',
        'CURRENCY_MISMATCH', 'DUPLICATE_SETTLEMENT', 'INVALID_RECORD', 'REFUND_MISMATCH'
    )),
    internal_amount_minor BIGINT,
    settlement_amount_minor BIGINT,
    internal_currency CHAR(3),
    settlement_currency CHAR(3),
    discrepancy_minor BIGINT NOT NULL DEFAULT 0 CHECK (discrepancy_minor >= 0),
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (settlement_record_id IS NOT NULL OR ingestion_error_id IS NOT NULL OR transaction_id IS NOT NULL)
);
CREATE UNIQUE INDEX uq_reconciliation_result_record
    ON reconciliation_results(run_id, settlement_record_id) WHERE settlement_record_id IS NOT NULL;
CREATE UNIQUE INDEX uq_reconciliation_result_error
    ON reconciliation_results(run_id, ingestion_error_id) WHERE ingestion_error_id IS NOT NULL;
CREATE UNIQUE INDEX uq_reconciliation_result_missing
    ON reconciliation_results(run_id, transaction_id) WHERE classification = 'MISSING_SETTLEMENT';
CREATE INDEX idx_reconciliation_results_classification ON reconciliation_results(run_id, classification);
