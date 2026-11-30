ALTER TABLE transaction_events DROP CONSTRAINT IF EXISTS uq_transaction_events_event_id;
CREATE UNIQUE INDEX uq_transaction_events_event_id ON transaction_events(event_id)
    WHERE event_id IS NOT NULL;
