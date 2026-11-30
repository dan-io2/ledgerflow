# API

All responses are JSON. Monetary values are integer minor units. Timestamps are UTC RFC 3339 values.

## `POST /api/v1/transactions`

Requires an `Idempotency-Key` header. Supported Phase 1 types are `game_purchase`, `subscription_purchase`, and `subscription_renewal`. Returns `201` for a new pending transaction, `200` for an identical replay, `409` for a key reused with a different payload, and `422` for validation failures.

```json
{
  "customer_id": "00000000-0000-4000-8000-000000000001",
  "product_id": "10000000-0000-4000-8000-000000000001",
  "type": "game_purchase",
  "amount_minor": 6999,
  "currency": "USD"
}
```

## `GET /api/v1/transactions`

Query parameters: `status`, `type`, `limit` (default 25, maximum 100), and `offset` (default 0). Response fields are `items`, `limit`, `offset`, and `total`.

## `GET /api/v1/transactions/{id}`

Returns one transaction or a typed `404` error.

## `GET /api/v1/health`

Returns `200` only when the API can reach PostgreSQL; otherwise returns `503`.

## `POST /api/v1/refunds`

Requires a unique `Idempotency-Key`. The original transaction must be a completed purchase, currency must match, and the requested amount cannot exceed the original amount minus all pending, processing, and completed refunds.

```json
{
  "original_transaction_id": "purchase-uuid",
  "amount_minor": 2500,
  "currency": "USD"
}
```

Returns `201` for a new pending refund, `200` for an identical replay, `404` when the original does not exist, `409` when its state or remaining amount disallows the refund, and `422` for validation/currency errors.

## Error envelope

```json
{
  "error": {
    "code": "validation_failed",
    "message": "request validation failed",
    "fields": {"amount_minor": "must be greater than zero"}
  }
}
```

## Operations authentication

Operations endpoints use the `ledgerflow_session` HttpOnly, SameSite=Strict cookie. `POST /api/v1/auth/login` accepts `{"email":"...","password":"..."}` and returns the user plus a CSRF token. Keep that token in memory or session storage and send it as `X-CSRF-Token` for every operations mutation. `GET /api/v1/auth/me` returns the current user; `POST /api/v1/auth/logout` invalidates the server-side session. Sessions expire after the configured duration. Failed credentials return `401`; missing/expired sessions return `401`; a `read_only` user attempting a mutation returns `403`.

## Operations queries

All routes below require an authenticated session:

| Method and path | Purpose |
|---|---|
| `GET /api/v1/ops/summary` | Posted volume, transaction/refund counts, open discrepancies, trend, and recent activity |
| `GET /api/v1/ops/monitoring` | Outbox backlog, processing failures, dead letters, and explicitly unavailable broker lag |
| `GET /api/v1/ops/transactions` | Paginated search by transaction ID or idempotency key plus `status` and `type` filters |
| `GET /api/v1/ops/transactions/{id}` | Transaction, processing timeline, and linked posting summary |
| `GET /api/v1/ops/ledger/postings/{id}` | Immutable posting header and debit/credit entries |
| `GET /api/v1/ops/settlements` | Recent uploaded batches and validation counts |
| `GET /api/v1/ops/reconciliations` | Immutable reconciliation history |
| `GET /api/v1/ops/reconciliations/{id}/results` | Paginated results, optionally filtered by `classification` |
| `GET /api/v1/ops/investigations` | Investigations and unresolved discrepancy candidates |
| `GET /api/v1/ops/investigations/{id}` | Investigation, discrepancy context, and ordered note history |

List routes use `limit` and `offset`; limits are capped at 100. Monetary values remain integer minor units in the API.

## Operations mutations

These routes additionally require the `operator` role and `X-CSRF-Token`:

- `POST /api/v1/ops/settlements`: multipart field `file`, CSV only, at most 10 MiB. Identical bytes return the existing content-hash batch rather than duplicate records.
- `POST /api/v1/ops/reconciliations`: `{"batch_id":"uuid","cutoff":"YYYY-MM-DD"}`. Creates a new immutable run.
- `POST /api/v1/ops/investigations`: `{"reconciliation_result_id":"uuid","note":"..."}`. Opens one investigation for a discrepancy and appends its first note.
- `PATCH /api/v1/ops/investigations/{id}`: `{"status":"in_review|resolved","note":"..."}`. Changes state and appends a note; it never edits prior notes.

Upload and reconciliation are delegated to the private Python service (`/internal/v1/settlements` and `/internal/v1/reconciliations`) with `X-Service-Token`. Those internal endpoints are not browser APIs and must not be exposed publicly.
