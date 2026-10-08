# Go implementation (go/)

## Stack
- Go 1.27 or newer (as in go.mod). Module name: `oxi2ohip`. Build with `CGO_ENABLED=0`.
- XML: `encoding/xml` with struct tags (namespaces `profile.fidelio.5.0`, `reservation.fidelio.5.0`).
- SQLite: `modernc.org/sqlite` only (pure Go). Never `mattn/go-sqlite3` or anything needing cgo.
- HTTP: `net/http` with a shared client, context timeouts, retry with backoff on 409/429/5xx/timeouts.
- OHIP models/clients: the specs are Swagger 2.0, so `cmd/specconv` (kin-openapi `openapi2conv`)
  first writes OpenAPI 3 copies to `internal/ohip/spec/`; then `oapi-codegen` generates ONLY the
  operation IDs in ../docs/ohip-operations.md. Both `internal/ohip/spec/` and `internal/ohip/gen/`
  are generated and never edited by hand.
- CLI: standard library `flag` or `spf13/cobra` (decide once, record in ../docs/decisions.md).
- Tests: `go test ./...`, golden files read from `../testdata/`. Use `-update` flag only when the
  user explicitly asks to refresh golden files.
- Desktop UI (phase 9 only): Wails v2 + React/TypeScript in `go/frontend/`.

## Package layout
| Package | Responsibility |
| --- | --- |
| cmd/oxi2ohip | CLI entry point (see ../docs/cli-contract.md) |
| internal/config | Load `.env` + settings file, validate, refuse production unless allowed |
| internal/auth | OAuth client_credentials token (enterpriseId), cache + refresh with mutex |
| internal/ohip | Thin wrappers over generated clients; headers x-app-key, x-hotelid |
| internal/ohip/opsdoc | Reads the operation list in ../docs/ohip-operations.md (used by cmd/specconv and tests) |
| internal/oxi | OXI XML structs + parser; PAN masking at load |
| internal/tokens | Payment-provider token file (`--tokens`), join on reservationId + last4; tokens print as [redacted] |
| internal/mapping | Load mapping/*.json, resolve codes, report conflicts |
| internal/catalogue | Load OHIP lists of values once per run, in-memory lookups |
| internal/transform | Pure OXI → OHIP JSON functions (profile, reservation) |
| internal/store | SQLite job store: entity, srcId, dstId, phase, status, attempt, lastError |
| internal/orchestrator | Worker pool, ordering (profiles before reservations), retries, resume |
| internal/preflight | Checks that block posting until cloud setup is complete |
| internal/report | Validation and reconciliation reports (JSON + CSV) |

## Commands (run from go/)
- Build: `go build ./...`
- Test: `go test ./...`
- Vet + format: `go vet ./...` and `gofmt -l .` (must print nothing)
- Lint (if installed): `golangci-lint run`
- Run: `go run ./cmd/oxi2ohip <command> ...`

## Go conventions
- Return errors, wrap with `fmt.Errorf("...: %w", err)`; no panics outside main.
- Optional OHIP fields use pointers + `omitempty` so absent values are omitted, never sent as "".
- JSON output for the CLI: sorted keys, 2-space indent (needed for cross-implementation diffs).
- Keep functions short; table-driven tests.
