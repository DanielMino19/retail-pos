# Retail POS

A small point-of-sale platform for shops and cafes, built as Go microservices
with a React touch UI. It is a portfolio project: the scope is deliberately
tight, but the parts that make retail systems hard are real: **prices that
must not change after the fact, stock that must not oversell, payments that
must not be charged twice, and receipts that must be produced exactly once per
sale.**

## The problem

A cashier taps products, presses **Pay**, and a thermal printer must produce
the receipt. In between there are flaky networks (the tablet retries), several
services (catalog, orders, printing) and one database per service. The design
answers three questions:

1. What if the client retries "create order"? -> **idempotency keys**
2. What if a service dies right after the payment? -> **transactional outbox**
3. How do services talk without tight coupling? -> **gRPC contracts (protobuf)**

## Architecture

```mermaid
flowchart LR
    UI["React POS (web)"] -->|REST/JSON| GW[gateway]
    GW -->|gRPC| CAT[catalog]
    GW -->|gRPC| ORD[orders]
    GW -->|gRPC| REC[receipts]
    ORD -->|gRPC: reserve/release stock| CAT
    REC -->|gRPC: poll + ack outbox| ORD
    CAT --- DB1[("catalog DB")]
    ORD --- DB2[("orders DB<br/>orders, lines, outbox_events")]
    REC --- DB3[("receipts DB")]
```

| Service | Responsibility | Port |
|---|---|---|
| `catalog` | Products, tax rates, price, stock per store; idempotent stock reservations | gRPC 9001 |
| `orders` | Create order (lines, totals, taxes), idempotency key, `open -> paid / cancelled`, outbox | gRPC 9002 |
| `receipts` | Consumes `order.paid`, renders ESC/POS bytes + plain-text preview, serves them | gRPC 9003 |
| `gateway` | REST/JSON facade for the browser; no state, no business logic | HTTP 8080 |
| `web` | React + TypeScript + Vite touch POS screen (nginx in Docker) | HTTP 3000 |

Each service owns its own PostgreSQL database and its own embedded SQL
migrations (golang-migrate, applied at start-up). Services only reach each
other through gRPC, never through another service's tables.

## Data flow of a sale

```mermaid
sequenceDiagram
    participant UI as Web UI
    participant GW as gateway
    participant ORD as orders
    participant CAT as catalog
    participant REC as receipts

    UI->>GW: POST /api/orders (Idempotency-Key: K)
    GW->>ORD: CreateOrder
    ORD->>ORD: key K seen? then return stored order
    ORD->>CAT: GetProducts (price + tax snapshot)
    ORD->>CAT: ReserveStock(order_id)
    ORD->>ORD: INSERT order + lines (status=open)
    ORD-->>UI: 201 order with totals
    UI->>GW: POST /api/orders/{id}/pay
    GW->>ORD: PayOrder
    Note over ORD: ONE DB transaction:<br/>UPDATE status=paid<br/>INSERT outbox_events(order.paid)
    ORD-->>UI: 200 order (paid)
    loop every 1s
        REC->>ORD: FetchPendingEvents
        ORD-->>REC: order.paid (full snapshot)
        REC->>REC: render ESC/POS + text, INSERT ... ON CONFLICT DO NOTHING
        REC->>ORD: AckEvents
    end
    UI->>GW: GET /api/orders/{id}/receipt (polls until 200)
    GW->>REC: GetReceipt
    REC-->>UI: preview text + ESC/POS (base64)
```

Money is always **integer cents**; tax rates are **basis points** (1900 = 19%).
Tax is rounded half-up per line, so the order total is exactly the sum of the
printed line amounts.

## Run it

Prerequisites: Docker with Compose.

```sh
docker compose up --build
# open http://localhost:3000
```

Try the API directly (the same key twice returns the same order):

```sh
curl -s 'localhost:8080/api/products?store_id=store-1'
curl -s -XPOST localhost:8080/api/orders -H 'Idempotency-Key: demo-1' \
  -d '{"store_id":"store-1","lines":[{"product_id":"00000000-0000-4000-8000-000000000001","quantity":2}]}'
```

Without Docker you need Go 1.26+, Node 22+ with pnpm and a PostgreSQL with
three databases (`catalog`, `orders`, `receipts`; see `deploy/postgres/init.sql`).
Start `catalog`, `orders`, `receipts`, `gateway` with `go run ./cmd/<name>`
(defaults point at `localhost`) and the UI with `cd web && pnpm install && pnpm dev`.

### Develop

```sh
make vet test build     # go vet, go test -race, go build
make proto              # regenerate gen/ (needs buf + protoc-gen-go + protoc-gen-go-grpc)
cd web && pnpm build    # typecheck + production build
```

Generated protobuf code is committed under `gen/`, so `go build ./...` works
without `buf`.

Repository tests (real PostgreSQL) are skipped unless these point at an empty
disposable database: `CATALOG_TEST_DATABASE_URL`, `ORDERS_TEST_DATABASE_URL`,
`RECEIPTS_TEST_DATABASE_URL`. CI runs them against a Postgres service container.

Example Kubernetes manifests live in [`deploy/k8s`](deploy/README.md).

## Layout

```
proto/            protobuf contracts (buf)        gen/        generated Go code (committed)
cmd/<service>/    one main.go per service         internal/   service code (domain, repo, gRPC)
web/              React + Vite frontend           deploy/     Postgres init + Kubernetes examples
docs/adr/         architecture decision records   docs/WALKTHROUGH.md  guided tour (Spanish)
```

## Design decisions

Short ADRs in [`docs/adr`](docs/adr):

1. [gRPC between services](docs/adr/0001-grpc-internal.md), REST only at the edge.
2. [Transactional outbox, consumed by polling](docs/adr/0002-transactional-outbox.md).
3. [Idempotency keys on order creation](docs/adr/0003-idempotency-keys.md).
4. [Monorepo with a single Go module](docs/adr/0004-monorepo.md).

Other choices worth knowing:

- **Domain logic is pure.** Totals, tax and the status state machine live in
  `internal/orders/domain.go` with no I/O, so they are tested with plain
  table-driven tests. Services depend on small interfaces (`Repository`,
  `Catalog`) and are tested with in-memory fakes.
- **Price snapshots.** An order copies name, price and tax rate into its own
  lines; later catalog changes never rewrite history.
- **Stock is reserved at order creation and released on cancel**, using a
  reservation table keyed by `(order_id, product_id)` so both calls are
  idempotent. This is a deliberately small saga; a production system would add a
  reservation expiry for abandoned open orders.
- **Errors do not leak.** Services map domain errors to gRPC codes; the gateway
  maps codes to HTTP statuses and replaces 5xx details with a generic message.

## Known limitations (MVP)

- No authentication/authorization, no payment provider (Pay just marks the
  order paid), single currency, no refunds or returns.
- Receipts target 80 mm printers in ASCII (accents are transliterated); sending
  bytes to a physical printer is out of scope (the UI offers the raw ESC/POS
  file for download).
- gRPC is plaintext inside the cluster; use mTLS or a service mesh in production.
- Open orders never expire (see the stock note above).

## License

MIT
