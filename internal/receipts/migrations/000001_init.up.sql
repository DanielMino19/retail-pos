-- One rendered receipt per paid order. The primary key makes the consumer
-- idempotent: re-processing the same order.paid event is a no-op.
CREATE TABLE receipts (
    order_id   uuid PRIMARY KEY,
    text       text NOT NULL,
    escpos     bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
