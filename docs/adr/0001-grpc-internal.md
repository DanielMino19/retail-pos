# 1. gRPC with protobuf for service-to-service calls

Status: accepted

## Context
Orders needs prices and stock from catalog; receipts needs events from orders;
the gateway needs all three. We want explicit, versioned contracts that are
checked at compile time, and calls that are cheap and typed.

## Decision
Internal calls use gRPC. Contracts live in `proto/` and are linted and
generated with `buf`. The generated Go code is **committed** (`gen/`) so the
repository builds with only the Go toolchain; CI regenerates it and fails if it
differs. The browser cannot speak gRPC conveniently, so a small `gateway`
translates REST/JSON to gRPC. It is hand-written rather than generated
(grpc-gateway) to keep the JSON shape (snake_case, int64 as numbers) and the
error mapping explicit.

## Consequences
- Breaking a contract is a compile error in the caller, not a runtime surprise.
- One more moving part (the gateway) and a manual JSON mapping to maintain.
- Plaintext gRPC inside the network; mTLS is a deployment concern.
