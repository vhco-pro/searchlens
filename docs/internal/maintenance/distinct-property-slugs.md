# Maintenance: give URL-prefix properties distinct output directories

## Definition

Outcome: Fix [vhco-pro/searchlens#3](https://github.com/vhco-pro/searchlens/issues/3) so `export.Slug` appends a short stable identifier derived from the full property string, preventing output directory collisions between URL-prefix properties whose paths differ only by `/` and `-`, and test that distinct URL prefixes write to separate parent directories.
Preserved contract: `searchlens export` and `searchlens inspect` keep writing `<out>/<site slug>/<UTC timestamp>/` with unchanged JSON schemas, exit codes and read-only behaviour.
Task base: `f1c80a51cce540f3527f2d115292c274f6473eed`
Affected paths: `internal/export/run.go`, `internal/export/run_test.go`
Verification inputs: `internal/export/run.go`, `internal/export/run_test.go`, `go.mod`, `go.sum`, `.golangci.yml`
Proposed change: Append an 8-character lowercase hex SHA-256 prefix of the raw property string to the readable slug in `export.Slug`, falling back to the 8-character hash alone when the sanitized prefix is empty, and add `TestSlugDistinctProperties` in `internal/export/run_test.go`.
Required checks: `go vet ./...`, `go test -count=1 ./...`, `golangci-lint run`, and `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`.

## Evidence

- Failing regression before the fix (base `f1c80a51cce540f3527f2d115292c274f6473eed` + `TestSlugDistinctProperties` in `internal/export/run_test.go`):
  - `go test -count=1 ./internal/export -run TestSlugDistinctProperties`: failed with `Slug("https://example.com/a/b/") == Slug("https://example.com/a-b/") == "https-example.com-a-b"; want distinct slugs`.
- Checks after the fix in `internal/export/run.go`:
  - `go vet ./...`: passed (exit 0).
  - `go test -count=1 ./...`: passed across all packages (`internal/bing`, `internal/crux`, `internal/export`, `internal/google`, exit 0).
  - `golangci-lint run`: `0 issues.` (exit 0).
  - `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`: exited 3 due to 4 pre-existing Go 1.27.4 standard library advisories (`GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, `GO-2026-7038`, fixed in `go1.27.5`); 0 vulnerabilities in required modules.

## Reviews

### R-1

Target: `6dcc117438fb6d6561a69891bc629d405c95dd9a`
Model: unknown
Isolation: procedural

```text
NO FINDINGS
```

## State

locally complete: required local checks observed (`go vet`, `go test -count=1`, `golangci-lint` passed; `govulncheck` reported only pre-existing Go 1.27.4 standard library advisories) and independent maintenance review R-1 returned no findings for `6dcc117438fb6d6561a69891bc629d405c95dd9a`. Stopped at the publication boundary (no push or PR without explicit publication request).
