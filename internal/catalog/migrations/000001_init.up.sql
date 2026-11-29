CREATE TABLE products (
    id          uuid PRIMARY KEY,
    sku         text NOT NULL UNIQUE,
    name        text NOT NULL,
    price_cents bigint NOT NULL CHECK (price_cents >= 0),
    tax_bps     integer NOT NULL CHECK (tax_bps BETWEEN 0 AND 10000)
);

CREATE TABLE store_stock (
    store_id   text NOT NULL,
    product_id uuid NOT NULL REFERENCES products (id),
    quantity   integer NOT NULL CHECK (quantity >= 0),
    PRIMARY KEY (store_id, product_id)
);

-- One row per (order, product). The primary key makes ReserveStock idempotent.
CREATE TABLE stock_reservations (
    order_id    uuid NOT NULL,
    product_id  uuid NOT NULL REFERENCES products (id),
    store_id    text NOT NULL,
    quantity    integer NOT NULL CHECK (quantity > 0),
    released_at timestamptz,
    PRIMARY KEY (order_id, product_id)
);
