CREATE TABLE operations_users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email TEXT NOT NULL,
    display_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('read_only', 'operator')),
    active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_operations_users_email_lower ON operations_users(lower(email));

CREATE TABLE operations_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES operations_users(id),
    token_hash CHAR(64) NOT NULL UNIQUE,
    csrf_hash CHAR(64) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_operations_sessions_expiry ON operations_sessions(expires_at);

CREATE TABLE investigations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    reconciliation_result_id UUID NOT NULL UNIQUE REFERENCES reconciliation_results(id),
    status TEXT NOT NULL CHECK (status IN ('open', 'in_review', 'resolved')),
    created_by UUID NOT NULL REFERENCES operations_users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at TIMESTAMPTZ
);
CREATE INDEX idx_investigations_status_updated ON investigations(status, updated_at DESC);

CREATE TABLE investigation_notes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    investigation_id UUID NOT NULL REFERENCES investigations(id),
    author_id UUID NOT NULL REFERENCES operations_users(id),
    note TEXT NOT NULL CHECK (char_length(note) BETWEEN 1 AND 4000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_investigation_notes_history ON investigation_notes(investigation_id, created_at, id);

CREATE INDEX idx_reconciliation_results_unresolved
    ON reconciliation_results(classification, created_at DESC) WHERE classification <> 'MATCHED';
