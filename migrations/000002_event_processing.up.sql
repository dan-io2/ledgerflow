ALTER TABLE outbox_events
    ADD COLUMN claimed_by TEXT,
    ADD COLUMN claimed_until TIMESTAMPTZ,
    ADD COLUMN next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now();
CREATE INDEX idx_outbox_claimable ON outbox_events(next_attempt_at, created_at)
    WHERE published_at IS NULL;

ALTER TABLE transaction_events ADD COLUMN event_id UUID;
CREATE UNIQUE INDEX uq_transaction_events_event_id ON transaction_events(event_id)
    WHERE event_id IS NOT NULL;

ALTER TABLE ledger_postings
    ADD COLUMN currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency ~ '^[A-Z]{3}$'),
    ADD COLUMN debit_total_minor BIGINT NOT NULL DEFAULT 1 CHECK (debit_total_minor > 0),
    ADD COLUMN credit_total_minor BIGINT NOT NULL DEFAULT 1 CHECK (credit_total_minor > 0),
    ADD CONSTRAINT ledger_postings_balanced_totals CHECK (debit_total_minor = credit_total_minor);

CREATE TABLE dead_letter_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL UNIQUE,
    aggregate_id UUID,
    topic TEXT NOT NULL,
    event_type TEXT,
    payload JSONB NOT NULL,
    error_message TEXT NOT NULL,
    failed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO ledger_accounts (id, code, name, account_type, currency) VALUES
    ('20000000-0000-4000-8000-000000000001', 'SETTLEMENT_RECEIVABLE_USD', 'Settlement Receivable', 'asset', 'USD'),
    ('20000000-0000-4000-8000-000000000002', 'MARKETPLACE_REVENUE_USD', 'Marketplace Revenue', 'revenue', 'USD')
ON CONFLICT (code) DO NOTHING;

CREATE FUNCTION reject_ledger_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'posted ledger records are immutable';
END;
$$;

CREATE TRIGGER ledger_postings_immutable
    BEFORE UPDATE OR DELETE ON ledger_postings
    FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();
CREATE TRIGGER ledger_entries_immutable
    BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

CREATE FUNCTION verify_ledger_posting_balance() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    debit_sum BIGINT;
    credit_sum BIGINT;
    entry_count BIGINT;
    invalid_currency_count BIGINT;
BEGIN
    SELECT
        COALESCE(sum(amount_minor) FILTER (WHERE side = 'debit'), 0),
        COALESCE(sum(amount_minor) FILTER (WHERE side = 'credit'), 0),
        count(*),
        count(*) FILTER (WHERE currency <> NEW.currency)
    INTO debit_sum, credit_sum, entry_count, invalid_currency_count
    FROM ledger_entries WHERE posting_id = NEW.id;

    IF entry_count < 2 OR invalid_currency_count > 0 OR
       debit_sum <> NEW.debit_total_minor OR credit_sum <> NEW.credit_total_minor OR
       debit_sum <> credit_sum THEN
        RAISE EXCEPTION 'ledger posting % is unbalanced or inconsistent', NEW.id;
    END IF;
    RETURN NEW;
END;
$$;

CREATE CONSTRAINT TRIGGER ledger_posting_balance_at_commit
    AFTER INSERT ON ledger_postings
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION verify_ledger_posting_balance();
