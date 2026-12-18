# Maintenance: bump Go toolchain to 1.27.5 for standard library security fixes

## Definition

Outcome: Update `go.mod` in [vhco-pro/searchlens](https://github.com/vhco-pro/searchlens) from `go 1.27.4` to `go 1.27.5` so `govulncheck` passes with no standard library advisories (`GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, `GO-2026-7038`) and CI is green on `main`.
Preserved contract: CLI flags, read-only API behaviour, JSON output schema and module dependencies remain unchanged (`golang.org/x/oauth2 v0.38.0` is already current).
Task base: `f1c80a51cce540f3527f2d115292c274f6473eed`
Affected paths: `go.mod`
Verification inputs: `go.mod`, `go.sum`, `.golangci.yml`, `.github/workflows/ci.yml`
Proposed change: Change the `go` directive in `go.mod` from `1.27.4` to `1.27.5`.
Required checks: `go vet ./...`, `go test -count=1 ./...`, `golangci-lint run`, and `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`.

## Evidence

- Baseline failure before the update (`f1c80a51cce540f3527f2d115292c274f6473eed`, Go 1.27.4):
  - `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`: exited 3 reporting 4 standard library vulnerabilities (`GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, `GO-2026-7038`, fixed in `go1.27.5`).
- Passing checks after updating `go.mod` to `go 1.27.5` (`GOTOOLCHAIN=auto`, observed `go version go1.27.5 darwin/arm64`):
  - `go vet ./...`: passed (exit 0).
  - `go test -count=1 ./...`: passed across all packages (`internal/bing`, `internal/crux`, `internal/export`, `internal/google`, exit 0).
  - `golangci-lint run`: `0 issues.` (exit 0).
  - `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`: `No vulnerabilities found.` (exit 0).

## Reviews

Pending independent maintenance review.

## State

review pending: all required checks passed locally on `go1.27.5`; awaiting independent maintenance review.
