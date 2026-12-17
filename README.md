# upi-reconciler

A Go service for ingesting UPI transactions, deduplicating retries, checking basic anomaly rules, and summarizing monthly spend.

## What is in here

- Storage (internal/store): store.Store interface with MemoryStore (for local runs without a DB) and PostgresStore (pgx/v5) using ON CONFLICT (fingerprint) DO NOTHING so retries do not double-count.
- Money and dedup: Amounts are tracked as int64 paise (100 paise = ₹1) instead of floats, and transactions are fingerprinted with SHA-256.
- Anomaly checks (internal/engine): Flags single high-value debits (>= 1000000 paise / ₹10,000) and repeat debits to the same merchant within a UTC day or 1-hour window when count is >= 3 and combined spend is >= 500000 paise (₹5,000).
- HTTP server (cmd/api, internal/handler): Exposes /health, /transactions, /transactions/csv, and /summary, and shuts down cleanly on SIGINT/SIGTERM.

## Layout

- cmd/api/          - server startup, routes, graceful shutdown
- internal/domain/  - transaction types
- internal/engine/  - reconciliation and anomaly rules
- internal/handler/ - JSON and CSV HTTP handlers
- internal/store/   - MemoryStore and PostgresStore
- migrations/       - SQL schema

## Run it

In-memory: go run ./cmd/api

With Postgres (Docker Compose): docker compose up -d

Set DATABASE_URL before running with Postgres:
$env:DATABASE_URL="postgres://postgres:postgres@localhost:5432/upi_reconciler?sslmode=disable"
go run ./cmd/api

Docker build and run (multi-stage build into distroless):
docker build -t upi-reconciler:local .
docker run --rm -p 8080:8080 upi-reconciler:local

## Tests

go build ./...
go vet ./...
go test -count=1 ./...

