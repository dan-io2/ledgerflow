# ADR 0001: Transactional outbox

- Status: Accepted
- Date: 2026-10-28

## Decision

Write the transaction aggregate and its integration event to PostgreSQL in the same transaction. A relay will later publish uncommitted outbox rows to Redpanda with at-least-once semantics. Consumers deduplicate their processing.

## Rationale

Directly committing PostgreSQL and then publishing creates a crash window where a valid financial transaction has no event. Publishing first creates the opposite window. Distributed transactions add disproportionate complexity. The outbox makes the database commit the durable handoff point and exposes backlog as queryable operational state.

## Consequences

Publication is not immediate, duplicate events are possible, and the relay needs leasing, retries, and age metrics. Consumers must be idempotent. These costs are explicit and testable.
