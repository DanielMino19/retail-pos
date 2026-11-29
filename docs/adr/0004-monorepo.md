# 4. Monorepo with a single Go module

Status: accepted

## Context
Four Go binaries and a frontend share protobuf contracts and a few helpers
(`internal/platform`, `internal/events`). They are developed and released by one
small team.

## Decision
One repository and one `go.mod`. Each service has its own `cmd/<name>` entry
point and `internal/<name>` package and is built into its own image from a shared
Dockerfile (`--build-arg SERVICE=<name>`). The frontend lives in `web/` with its
own `package.json`.

## Consequences
- A contract change and all its callers land in one atomic commit and one CI run.
- Simple dependency management; no cross-repo versioning of the protobuf code.
- All services share a Go version and dependency set, and CI builds everything on
  every change. If teams or release cadences diverge, `go.work` or separate
  modules/repos are an easy next step because services only depend on `gen/`
  and `internal/events`, not on each other's internals.
