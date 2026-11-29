# 3. Idempotency keys on order creation

Status: accepted

## Context
Tablets on shop Wi-Fi time out and retry. A retried "create order" must not
create a second order or reserve stock twice.

## Decision
`POST /api/orders` requires an `Idempotency-Key` header. The key is stored in
`orders.idempotency_key` with a UNIQUE constraint, together with a hash of the
normalised request (store + merged, sorted lines).

- Same key, same request -> the original order is returned (HTTP 200 instead of 201).
- Same key, different request -> `409 Conflict` (a client bug, never silently accepted).
- Two identical requests racing -> the UNIQUE constraint decides the winner;
  the loser releases its stock reservation and returns the winner's order.

The UI generates one key per cart content, so pressing Pay again after a network
error is safe. Stock reservations and releases are themselves idempotent per
`order_id`. `PayOrder` and `CancelOrder` are idempotent by state: paying a paid
order is a no-op and emits no second event.

## Consequences
- Keys are kept forever (they live on the order row); a TTL cleanup job would be
  needed at very high volume.
- Safety relies on the database constraint, not on application-level locking.
