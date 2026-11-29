# 2. Transactional outbox, consumed by polling over gRPC

Status: accepted

## Context
When an order is paid, a receipt must be produced. If orders updated its own
table and then published to a broker, a crash between the two steps would lose
the event (or publish an event for a payment that rolled back). This is the
dual-write problem.

## Decision
`PayOrder` updates the order and inserts an `order.paid` row into
`outbox_events` **in the same database transaction**. The event carries a full
snapshot of the order. The receipts service polls
`OutboxService.FetchPendingEvents` (every second), renders and stores the
receipt, then calls `AckEvents`.

We chose polling over a message broker (Kafka/NATS/RabbitMQ) because it is the
simplest thing that is robust: no extra infrastructure, and events are never
lost because they stay in Postgres until acknowledged.

Delivery is **at-least-once**: a crash between "save receipt" and "ack" replays
the event. The consumer is idempotent (`receipts.order_id` is the primary key
and the insert uses `ON CONFLICT DO NOTHING`). A malformed event is logged and
skipped so it cannot block the queue; a failing one stops the batch and is
retried on the next poll.

## Consequences
- Receipt latency is up to the polling interval (1 s); fine for a POS.
- Ordering is by outbox id; a single consumer is assumed (several consumers
  would still be correct thanks to idempotency, but would duplicate work; add
  `FOR UPDATE SKIP LOCKED` leasing if receipts is scaled out).
- If we later adopt a broker, a relay can publish from the same outbox table
  without changing the orders transaction.
