CREATE TABLE orders (
    id              uuid PRIMARY KEY,
    store_id        text NOT NULL,
    status          text NOT NULL CHECK (status IN ('open', 'paid', 'cancelled')),
    subtotal_cents  bigint NOT NULL,
    tax_cents       bigint NOT NULL,
    total_cents     bigint NOT NULL,
    -- Idempotency: one order per client-supplied key. request_hash detects a
    -- key being reused with a different payload.
    idempotency_key text NOT NULL UNIQUE,
    request_hash    text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    paid_at         timestamptz
);

CREATE TABLE order_lines (
    order_id         uuid NOT NULL REFERENCES orders (id),
    position         integer NOT NULL,
    product_id       uuid NOT NULL,
    sku              text NOT NULL,
    name             text NOT NULL,
    quantity         integer NOT NULL CHECK (quantity > 0),
    unit_price_cents bigint NOT NULL,
    tax_bps          integer NOT NULL,
    net_cents        bigint NOT NULL,
    tax_cents        bigint NOT NULL,
    PRIMARY KEY (order_id, position)
);

-- Transactional outbox: rows are written in the same transaction as the state
-- change they describe, and published (acknowledged) later by a consumer.
CREATE TABLE outbox_events (
    id           bigserial PRIMARY KEY,
    event_type   text NOT NULL,
    aggregate_id uuid NOT NULL,
    payload      jsonb NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_events_pending ON outbox_events (id) WHERE published_at IS NULL;
