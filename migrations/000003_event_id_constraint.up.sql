DROP INDEX IF EXISTS uq_transaction_events_event_id;
ALTER TABLE transaction_events
    ADD CONSTRAINT uq_transaction_events_event_id UNIQUE (event_id);
