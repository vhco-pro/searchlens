---
status: complete
status_description: "Shipped in PR #2. The live sign-in check is tracked in #1."
issue: null
branch: feat/search-exports
goal: "One command saves a site's Search Console, Bing Webmaster and CrUX data as dated read-only JSON files that say which days are final."
covers:
  - cmd/
  - internal/
  - .github/workflows/
  - .golangci.yml
  - go.mod
  - README.md
---

# Plan: Search exports

searchlens gets its first feature: a Go command that reads a site's search data from Google Search Console,
Bing Webmaster Tools and the Chrome UX Report and saves it as dated JSON files. It only reads.

## Context

### Owner summary

The vh-adlc SEO assessment reports Search Console and Bing as coverage gaps unless someone supplies an
export, and the measured change loop in vh-adlc #168 needs a Search Console baseline and a comparison for
the same pages. burns-gsc does this, but it is days old and ships write tools. This feature builds the read
part ourselves, small.

What you get: `searchlens auth google` signs in with your own Google OAuth desktop client, read-only
scope. `searchlens export` writes one new directory per run with `google.json`, `bing.json` and
`crux.json`, plus `run.json` written last. Google data comes in three groupings (daily totals, by page, by
page and query), fetched one day at a time as Google recommends, and carries `settled_through`: the last
day Google has finished counting, taken only from what Google returned. Bing's finality is recorded as
unknown. CrUX always covers its own last 28 days, recorded as such. A source without credentials, or one
that fails, is written as a gap with a short fixed reason, never as zeros and never with the API's own
error text. `searchlens inspect` saves URL Inspection results for named pages.

Left out: GA4, any write call (sitemap submit, Indexing API, Bing URL submit), analysis and reports,
country and device splits, image or video search, a hosted mode, release binaries and a container. You
install it with `go install`. Wiring it into vh-adlc is later work under #168.

Defaults and risks: the Google token lives in your user config directory with mode 0600; Bing and CrUX
keys come from environment variables. With the Google consent screen in Testing, Google expires the
sign-in after seven days; the README says how to avoid that and how to sign in again. Tests use local
fakes only, so a live sign-in is a step you run once by hand. Rows that Google changes while a day is being
paged can be missed or doubled; that is a stated limit.

You chose a command only, with no MCP server, and a public repository, so CI runs on GitHub.

Spec review R-1 returned 12 should-fix findings and a nit; all are applied in this revision. Nothing is
built yet. Accepting this authorizes the implementation on a feature branch in this repository; pushing,
opening a PR and merging each still need your request.

### Background

Harm. Without first-party search data, an SEO assessment cannot say what search engines actually show or
send, and a site change cannot be measured. The vh-adlc SEO reference records Search Console, Bing
Webmaster Tools and Ahrefs without an export as coverage gaps (`plugins/vh-adlc/references/seo.md:102` in
michielvha/vh-adlc at `3fa0314a`), and #168 needs "a Search Console baseline for those pages: clicks,
impressions, average position and click-through rate over a stated date range" (`gh issue view 168
--repo michielvha/vh-adlc`).

Simplest alternative. Download exports by hand from the Search Console and Bing web interfaces before each
assessment or comparison. That works for an occasional assessment. It does not give #168 repeatable
same-page baselines, and the web exports carry no marker for days Google is still counting.

Why a small tool beats it. The APIs already return what is needed, and a command can save it the same way
every time. The ready-made option, burns-gsc, was created on 2026-12-08 (`gh repo view
burnszilla/burns-gsc`), runs about 9,600 lines of JavaScript, and includes write tools such as
`lib/indexing.mjs`. This feature keeps only the read calls.

What the APIs give, from their references (Sources):

- Search Analytics `query` takes a date range, dimensions including `date`, `page` and `query`, `rowLimit`
  up to 25,000 and a `startRow` offset. Days without data are omitted. With `dataState: all` and the
  `date` dimension it returns `metadata.first_incomplete_date` when the range holds incomplete days, after
  which values "may still change noticeably". Dates are in Pacific time. Google recommends querying one
  day at a time and paging by 25,000 rows until an empty page; the method exposes at most 50,000 rows per
  day per search type, and grouping by page or query drops some data.
- URL Inspection `index:inspect` returns the indexed status of one URL, with a quota of 2,000 queries a
  day per site. Both methods accept the `webmasters.readonly` scope. Sign-in and refresh go through
  Google's OAuth token endpoint, and a Testing-status consent screen gives refresh tokens that expire after
  seven days.
- Bing `GetQueryStats` and `GetPageStats` take `siteUrl` and an API key; Microsoft says the data updates
  weekly.
- CrUX `records:queryRecord` needs an API key and returns metrics for an origin or URL over its own
  collection period, optionally per form factor. A form factor with too little data returns not found even
  when the all-devices record exists.

## Scope

In scope:

- A Go module `github.com/vhco-pro/searchlens` with one binary, `searchlens`, and three commands: `auth
  google`, `export` and `inspect`.
- Google Search Console reads: Search Analytics for search type `web`, the sitemaps list and URL
  Inspection.
- Bing Webmaster query and page statistics, and CrUX origin metrics.
- A GitHub CI workflow running the checks below, replacing the template's release workflow, Dockerfile,
  GoReleaser and GitVersion files.
- A README with setup and usage.

Out of scope, by name: GA4; every write call, including sitemap submission, the Indexing API and Bing URL
submission; analysis such as decay, cannibalization or reports; country, device and search appearance
splits; search types other than `web`; a hosted or multi-user mode; release binaries, Homebrew and
containers; and changes to vh-adlc.

Not handled: rows Google changes between two page requests for the same day can be missed or appear
twice; the export does not take a consistent snapshot, because the API offers none (R-1 F-04).

## Design

**Commands.**

- `searchlens auth google --client <file>` reads the user's OAuth desktop client JSON, opens Google's
  consent page in the browser with a loopback redirect to `127.0.0.1`, PKCE and a random `state`, requests
  only `https://www.googleapis.com/auth/webmasters.readonly`, exchanges the code at Google's token
  endpoint and saves the token to `<os.UserConfigDir>/searchlens/google-token.json`, directory mode 0700
  and file mode 0600. The client file path is stored next to it so later runs can refresh the token; the
  file itself is not copied.
- `searchlens export --site <property> --from <date> --to <date> [--out <dir>] [--bing-site <url>]
  [--origin <origin>]` writes a new run directory `<out>/<site slug>/<UTC timestamp>/`. `--out` defaults
  to `exports`. For `sc-domain:example.com`, `--bing-site` defaults to `https://example.com/` and
  `--origin` to `https://example.com`. For a URL-prefix property such as `https://example.com/pets/`,
  `--bing-site` defaults to the property URL and `--origin` to its scheme and host,
  `https://example.com`. An `--origin` with a path, query or fragment is refused before any request.
- `searchlens inspect --site <property> --url <url> [--url ...] [--out <dir>]` writes `inspect.json` in a
  new run directory.

**Endpoints.** These are the only requests searchlens sends:

- OAuth: `POST https://oauth2.googleapis.com/token`, for the code exchange and refresh. The consent page
  on `accounts.google.com` opens in the user's browser; searchlens does not request it.
- Google data: `POST https://www.googleapis.com/webmasters/v3/sites/<site>/searchAnalytics/query`,
  `GET https://www.googleapis.com/webmasters/v3/sites/<site>/sitemaps` and
  `POST https://searchconsole.googleapis.com/v1/urlInspection/index:inspect`.
- Bing: `GET https://ssl.bing.com/webmaster/api.svc/json/GetQueryStats` and `.../GetPageStats`.
- CrUX: `POST https://chromeuxreport.googleapis.com/v1/records:queryRecord`.

The HTTP client follows no redirects. There is no flag, command or code path for any other request.

**Sources.** Each source runs on its own; one failing never stops the others.

- Google. Totals: one Search Analytics request over the whole range with dimension `date`, `type: web`
  and `dataState: all`; it returns at most one row per day, so it needs no paging. `settled_through` is
  the day before `metadata.first_incomplete_date` when Google returns it; otherwise the latest date in the
  totals rows; and `null` when there are no rows. The requested `--to` never sets it. Details: for each
  day in the range, the `date,page` and `date,page,query` groupings are paged by 25,000 rows until an
  empty page. A day whose grouping reaches 50,000 rows is listed in `row_cap_reached`. The file states
  that page and query groupings omit some data, so their sums can be lower than the totals. It also holds
  the property's sitemaps list.
- Bing, when `BING_API_KEY` is set. `GetQueryStats` and `GetPageStats`, keeping rows dated inside the
  range. `finality` is `unknown`, since Bing updates weekly and gives no finality signal, and
  `latest_date` is the latest date among the kept rows, or `null`.
- CrUX, when `CRUX_API_KEY` is set. `records:queryRecord` for the origin, once for all devices and once
  each for `PHONE` and `DESKTOP`. The file records the effective `origin` and each view's collection
  period, separate from `--from` and `--to`, since CrUX always covers its own last 28 days. Each view is
  stored on its own; a view that returns 404 is recorded as `no_data`. The source is `ok` when any view
  has data and a `gap` with reason `no CrUX data` when all three return 404. A 404 is never a failure.
- Inspect. One `index:inspect` call per URL, keeping the returned index status as is. A 429 is not retried
  here: that URL and every later one is written as a gap with reason `quota`, and the later ones are not
  requested.

**Files.** Every file has `schema_version: 1`, `source`, `site`, the requested range and settings,
`fetched_at` in UTC, and `status` of `ok` or `gap`. An `ok` file holds the rows with the API's own field
names and values, and `timezone` (`America/Los_Angeles` for Google). A `gap` file holds `reason`, one of
a fixed set: `not configured`, `sign-in expired`, `http <status>`, `quota`, `timeout`, `network` or `no
CrUX data`. The API's error text is never saved. A missing number is never written as zero. `run.json`
is written last and lists each source's status.

**Failure, retry and concurrency.** Requests use a context with a 30-second timeout. In `export`, a 429 or
5xx is retried at most three times with backoff; after that the source becomes a gap. A refresh that
Google answers with `invalid_grant` makes the Google source a gap with reason `sign-in expired`, and the
message tells the user to run `searchlens auth google`. Every file is written to a temporary name and
renamed. The run directory is created with `os.Mkdir`, so two runs in the same second fail rather than
mix files; the second run reports the clash. If creating the directory or writing any file fails, the
command stops, writes no `run.json` and exits 1, so a directory without `run.json` is an incomplete run.
A token refresh writes the token file the same way. The exit code is 0 when every source is `ok`, `not
configured` or `no CrUX data`, and 1 otherwise.

**Secrets.** Tokens, the client secret and API keys never appear in files under the run directory, in
logs or in error messages. Bing and CrUX keys travel in the request URL, and Go's request errors include
that URL, so neither request URLs nor raw request errors are logged or saved; only the fixed reasons
above are.

**Interface.** A command only, with no MCP server: agents run it and read the files, and #168 wants
saved exports. Owner decision, 2026-12-09.

**Checks.** The repository is public (owner decision, 2026-12-09), so a GitHub workflow runs `go test
./...`, `go vet ./...`, `golangci-lint run` and `govulncheck ./...` on push and pull request.

**Upgrade and rollback.** This is the first version. Later versions bump `schema_version` when a file's
shape changes; a reader checks it.

**Layout.** `cmd/searchlens/main.go` does the wiring; `internal/google`, `internal/bing`, `internal/crux`
and `internal/export` hold the logic. Dependencies: `golang.org/x/oauth2` for the sign-in and refresh, and
the standard library for HTTP and JSON. No Google API client library.

## Acceptance Criteria

- [ ] AC-01: `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly`
  scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory. A later
  run refreshes an expired access token, and a refresh answered with `invalid_grant` gives the `sign-in
  expired` gap and tells the user to sign in again.
      Evidence: R-2 at `118d213`: not verified. The tests pass; the live sign-in and export against a real property were not run.
      Evidence: R-3 at `7cd5252`: not verified. Only local fakes were run; the live sign-in stays with the owner.
      Evidence: R-5 at `5693d10`: not verified. Only local fakes were run; the live sign-in stays with the owner.
      Residual: https://github.com/vhco-pro/searchlens/issues/1
- [x] AC-02: `searchlens export` writes a new run directory whose `google.json` holds the totals rows,
  every row of the two detail groupings for each day across all pages, `settled_through` set only from
  what Google returned, `row_cap_reached` with the capped days, and the sitemaps list.
      Evidence: `go test -count=1 -v ./internal/google -run TestExport`, `357064a`, 5 subtests pass: `settled_through` from `first_incomplete_date`, the first requested day incomplete, no rows (`null`) and trailing days missing without metadata; exact keys, paging over full and empty pages, `row_cap_reached` and sitemaps. Fakes only; no real property was queried.
- [x] AC-03: With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range,
  `finality: unknown` and `latest_date`. With `CRUX_API_KEY` set, `crux.json` holds the effective origin
  and each view's metrics or `no_data`, with its collection period.
      Evidence: `go test -count=1 -v ./internal/bing ./internal/crux`, `ca7ccdc`, TestBing, TestSiteURL, TestOrigin and TestCrUX pass: in-range `/Date(...)/` rows kept, newer rows ignored for `latest_date`, an empty range, a path-based property's origin, a refused `--origin` path, ALL and PHONE data with DESKTOP `no_data`, and ALL data kept with PHONE an `http 503` gap and DESKTOP still requested. Fakes only.
- [x] AC-04: A source without credentials is a `gap` with reason `not configured`. A source that fails is
  a `gap` with one of the fixed reasons. The other sources still write, `run.json` lists every status, and
  the exit code follows Design. A failed local write leaves no `run.json` and exits 1.
      Evidence: `go test -count=1 -v ./internal/export -run TestGaps` and `go test ./internal/google -run TestAuth`, `17feb01`, pass: 403, four 503s and a timeout each give a Google gap with its reason while CrUX writes `ok` and `run.json` lists all three, exit 1; no credentials exit 0; a read-only output directory exits 1 with no `run.json`; a malformed token file is a `not configured` gap rather than a stop (also seen with the built binary: three files and `run.json`, exit 0).
- [x] AC-05: `searchlens inspect` writes `inspect.json` with each URL's returned index status. After a
  429, that URL and every later one is a `quota` gap, and the later ones are never requested.
      Evidence: `go test -count=1 -v ./internal/google -run TestInspect`, `357064a`, pass: the first URL keeps its index status, the second and third are `quota` gaps and the third is never requested; `inspect` wiring checked by hand with the built binary (no sign-in, `inspect.json` written). Fakes only.
- [x] AC-06: No file in a run directory, log line or error message contains the access token, refresh
  token, client secret or an API key, including when an API error or a request error contains them.
      Evidence: `go test -count=1 -v ./internal/export -run TestNoSecrets` and `go test ./internal/google -run TestAuth`, `17feb01`, pass: API error bodies echoing all five fake secrets and a Bing transport error carrying its keyed URL leave none of them in the 8 output files or the run log, and a consent redirect whose `error` echoes the client secret leaves it out of the `auth google` error. The command's stderr is that log, plus local-failure messages that hold only paths.
- [x] AC-07: Every request searchlens sends matches a method, scheme, host and path in the Design endpoint
  list, and a redirect is never followed.
      Evidence: `go test -count=1 -v ./... -run TestReadOnly`, `357064a`, pass: sign-in, refresh, export and inspect send only requests in the Design endpoint list and exercise each one; a 302 is not followed. A mutation that let redirects through made the test fail.
- [x] AC-08: The CI workflow in Design runs and passes, and the README
  explains creating the OAuth desktop client, the consent screen's seven-day expiry in Testing and how to
  sign in again, the environment variables and each command.
      Evidence: R-2 at `118d213`: not verified. The README covers each item; no hosted CI run was observed before the push.
      Evidence: GitHub Actions CI runs 48412865230 (push) and 48412870990 (pull_request) at `d875626`: job `check` succeeded on both. The README covers the OAuth desktop client, the seven-day Testing expiry and signing in again, the environment variables and each command.
      Evidence: R-3 at `7cd5252`: not verified. CI passed at `d875626`, but no hosted run existed for the reviewed commit.
      Evidence: R-5 at `5693d10`: met. CI runs 48414966047 (push) and 48414979086 (pull_request) passed at that commit.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | `go test ./internal/google -run TestAuth`: an `httptest` fake token endpoint checks the scope list and the PKCE verifier, a mismatched `state` is refused, and the test stats the token file and directory modes. Two more cases start a new run with an expired access token: one refresh succeeds, one returns `invalid_grant`. Once, by hand: the owner signs in against a real property and runs one export. |
| AC-02 | `go test ./internal/google -run TestExport`: the fake returns totals with and without `first_incomplete_date`, including one where it is the first requested day, an empty totals response, and trailing days missing without metadata; detail days with two full pages and an empty one, and one day with 50,000 rows. The test checks the exact exported keys, `settled_through` in each case, `row_cap_reached` and the sitemap entries. |
| AC-03 | `go test ./internal/bing ./internal/crux`: Bing fakes return rows inside and outside the range in Bing's `/Date(...)/` format, newer rows outside the range, and a range with no matching rows. CrUX fakes cover a path-based URL-prefix property, an `--origin` with a path that is refused, a historical export range, and all-devices and phone data with a desktop 404. |
| AC-04 | `go test ./internal/export -run TestGaps`: with CrUX configured and succeeding, separate cases where Google returns 403, returns 503 four times, and times out; a case with no credentials at all that exits 0; and a case whose output directory is read-only, which leaves no `run.json` and exits 1. |
| AC-05 | `go test ./internal/google -run TestInspect`: three URLs; the fake returns a result for the first and 429 for the second, and records that the third is never requested. |
| AC-06 | `go test ./internal/export -run TestNoSecrets`: a run with fake secrets where an API error body echoes the refresh token and a Bing request fails with a transport error carrying its keyed URL; the test searches every output file and the captured log and stderr for each secret. |
| AC-07 | `go test ./... -run TestReadOnly`: every fake records each request through a transport that maps the real hosts to it, and the test checks method, scheme, host and path against the endpoint list for sign-in, refresh, export and inspect; a fake that answers with a redirect shows it is not followed. |
| AC-08 | The CI run on the feature branch's last commit, and a reading of the README. |

## Tasks

- [x] T1 `go.mod`, `cmd/searchlens/main.go`, `.github/workflows/ci.yml`, `.golangci.yml`, and removal of `Dockerfile`, `.goreleaser.yml`, `gitversion.yml` and `.github/workflows/build-and-release.yaml` - the module, a command skeleton and the CI workflow from Design; `go build ./... && go vet ./... && golangci-lint run` pass (AC-08)
      Evidence: `golangci-lint config verify && go build ./... && go vet ./... && golangci-lint run` on Linux with Go 1.27.4 and golangci-lint 2.14.0: exit 0, `0 issues`; `go run ./cmd/searchlens` prints the usage and exits 2; `govulncheck ./...`: no vulnerabilities. The workflow pins checkout, setup-go and golangci-lint-action by commit; its first run happens on ship. AGENTS.md now lists these commands.
- [x] T2 `internal/export/client_test.go` - failing tests for the shared HTTP client: a redirect is not followed, a 429 or 5xx is retried at most three times, and failures map to the fixed reasons without the request URL or error text; they fail because the client does not exist (AC-04, AC-06, AC-07)
      Evidence: `go test -count=1 ./internal/export` before the client existed: build failure, `undefined: Client`, `undefined: NewClient`, `undefined: Reason`.
- [x] T3 `internal/export/client.go` - the shared client, passed to each source through a `Doer` interface the source declares; T2 passes (AC-04, AC-06, AC-07)
      Evidence: `go test -count=1 -v ./internal/export`: the 5 T2 tests pass (redirect, retries with 5 cases, no retries, errors hiding the URL, fixed reasons); `go vet ./...` and `golangci-lint run`: 0 issues.
- [x] T4 `internal/google/auth_test.go` - failing `TestAuth` cases from the Test Plan: scope list, PKCE verifier, refused `state`, file modes, refresh and `invalid_grant`; they fail because sign-in does not exist (AC-01)
      Evidence: `go test -count=1 ./internal/google` before sign-in existed: build failure, `undefined: Store`, `undefined: Login`. `fake_test.go` adds the fake that maps every Google host to one `httptest` server and records each request.
- [x] T5 `internal/google/auth.go`, `cmd/searchlens/main.go` - `auth google`, token storage and refresh; T4 passes (AC-01)
      Evidence: `go test -count=1 -v -run TestAuth ./internal/google`: 6 pass (sign-in with scope, PKCE and state checks and modes 0700/0600, an existing 0755 directory tightened, a forged state refused with no exchange and no file, refresh saving the new token, `invalid_grant` giving `sign-in expired` without the refresh token in the error text, no file giving not configured); `go vet ./...`, `golangci-lint run`: 0 issues; `govulncheck ./...`: none. Adds `golang.org/x/oauth2` v0.38.0 and `internal/export/file.go` (atomic writes, local-failure marking) that the token file and later the run files share. The browser sign-in against Google stays for the owner's manual check.
- [x] T6 `internal/google/export_test.go` - failing `TestExport` cases from the Test Plan; they fail because the export does not exist (AC-02)
      Evidence: `go test -count=1 ./internal/google` before the export existed: build failure, `undefined: API`.
- [x] T7 `internal/google/export.go` - totals, per-day detail paging, `settled_through`, `row_cap_reached` and sitemaps; T6 passes (AC-02)
      Evidence: `go test -count=1 -v -run TestExport ./internal/google`: 5 pass (four `settled_through` cases: day before `first_incomplete_date`, the day before the first requested day, `null` with no rows, the latest row date without metadata; and the exact keys, 50,003 page rows over three pages with an empty one, 5 and 4 detail requests, the capped day and the sitemap); `go vet ./...`, `golangci-lint run`: 0 issues.
- [x] T8 `internal/google/inspect_test.go` - failing `TestInspect` with three URLs and a 429 on the second; it fails because inspect does not exist (AC-05)
      Evidence: `go test -count=1 ./internal/google` before inspect existed: build failure, `api.Inspect undefined (type *API has no field or method Inspect)`.
- [x] T9 `internal/google/inspect.go` - URL Inspection that stops at a 429; T8 passes (AC-05)
      Evidence: `go test -count=1 -v -run TestInspect ./internal/google`: pass; the first URL keeps `indexStatusResult` as returned, the second and third are `quota` gaps and the third is never requested; `go vet ./...`, `golangci-lint run`: 0 issues. A refused sign-in also stops the loop, since every later call would fail the same way.
- [x] T10 `internal/bing/bing_test.go`, `internal/crux/crux_test.go` - failing Bing and CrUX cases from the Test Plan; they fail because the sources do not exist (AC-03)
      Evidence: `go test -count=1 ./internal/bing ./internal/crux` before the sources existed: build failures, `undefined: API`, `undefined: SiteURL`, `undefined: Origin`.
- [x] T11 `internal/bing/bing.go`, `internal/crux/crux.go` - the Bing and CrUX sources and origin derivation; T10 passes (AC-03)
      Evidence: `go test -count=1 -v ./internal/bing ./internal/crux`: pass (Bing: 2 of 5 rows kept in the range from `/Date(ms-0700)/`, `finality: unknown`, `latest_date` ignoring newer rows outside the range, `null` and empty lists for an empty range, the site URL derivation; CrUX: origin derivation for both property kinds and refusal of a path, query, fragment or bare host, ALL and PHONE kept with CrUX's own collection period and DESKTOP `no_data`, all three 404s giving `no CrUX data`, a 403 giving `http 403`); `go vet ./...`, `golangci-lint run`: 0 issues. `export.ErrNotConfigured` and `export.ErrNoCrUXData` join the fixed reasons. CrUX takes no range, so a historical range cannot change its period; T12 checks the file header.
- [x] T12 `internal/export/run_test.go` - failing `TestGaps` and `TestNoSecrets` from the Test Plan; they fail because the run does not exist (AC-04, AC-06)
      Evidence: `go test -count=1 ./internal/export` before the run existed: build failure, `undefined: export.Source`, `undefined: export.Run`.
- [x] T13 `internal/export/run.go`, `cmd/searchlens/main.go` - the run directory, atomic file writes, `run.json`, exit codes and the `export` and `inspect` commands; T12 passes (AC-04, AC-06)
      Evidence: `go test -count=1 -v -run "TestGaps|TestNoSecrets" ./internal/export`: pass (403, four 503s with 4 requests and a timeout each give a Google gap while CrUX writes ok, exit 1; no credentials exit 0; a read-only `--out` gives an error, exit 1 and no `run.json`; a second run in the same second fails; 8 files and the log hold none of the 5 fake secrets, and a refused refresh logs the `searchlens auth google` hint). The T12 fake token endpoint now answers with `Content-Type: application/json` as Google does; without it oauth2 parsed the body as a form and saw `http 400`. `go vet ./...`, `golangci-lint run`: 0 issues; `govulncheck ./...`: no vulnerabilities. Built binary with an empty config dir: `export` wrote three `not configured` files and `run.json`, exit 0; `--to` before `--from` and an `--origin` with a path exit 2 before any request; `inspect` wrote `inspect.json`, exit 0.
- [x] T14 `internal/export/readonly_test.go` - `TestReadOnly` over sign-in, refresh, export and inspect through a transport mapping the real hosts to fakes; `go test ./... -run TestReadOnly` passes (AC-07)
      Evidence: `go test -count=1 -v ./... -run TestReadOnly`: pass. A sign-in sends one code exchange; with a token already inside the expiry margin, export refreshes it, and export and inspect exercise every endpoint in the Design list with no request outside it (token endpoint hit at least twice). A fake answering 302 gives `crux.json` reason `http 302` after one request. Mutation check: with `CheckRedirect` returning nil, the redirect case fails (requests to `elsewhere.example`, reason `timeout`); restored. The test was written after T13, so it passed on its first run; the mutation shows it can fail. `golangci-lint run`: 0 issues.
- [x] T15 `README.md` - setup and usage: the OAuth desktop client, the seven-day expiry in Testing and signing in again, the environment variables and each command; a reading finds each item (AC-08)
      Evidence: A reading of `README.md` against Design and the code finds the OAuth desktop client steps, the seven-day refresh-token expiry in Testing and the `searchlens auth google --client <file>` command to sign in again, `BING_API_KEY` and `CRUX_API_KEY`, and the `auth google`, `export` and `inspect` commands with every flag `cmd/searchlens/main.go` defines and its default; the development commands match `AGENTS.md` and `ci.yml`. The template text and badges are gone.
- [x] T16 `internal/google/auth_test.go` - failing `TestAuth` cases: a sign-in with a relative `--client` path still refreshes from another directory, a malformed token file is `not configured`, a consent redirect whose `error` echoes the client secret keeps it out of the error, and a refresh answered 503 and then 200 is retried; `go test ./internal/google -run TestAuth` fails on each (AC-01, AC-04, AC-06)
      Evidence: `go test -count=1 ./internal/google -run TestAuth` with the first three cases against the old signature: a relative `--client` fails from another directory with `not configured: reading the OAuth client file: open client_secret.json`; the refused consent returns `access not granted: CLIENT-SECRET-X`; a malformed token file is a local failure, not `not configured`. With the 503-then-200 case, which passes the export client to `TokenSource`: build failure, `cannot use fake.client() (value of type *export.Client) as *http.Client value`.
- [x] T17 `internal/google/auth.go`, `cmd/searchlens/main.go`, `internal/export/run_test.go`, `internal/export/readonly_test.go` - store the client file's absolute path, treat an unreadable token file as not configured, drop the redirect's error text, and retry a refresh on a 429 or 5xx with the export client's retry policy; T16 passes and `go test ./...` passes (AC-01, AC-04, AC-06)
      Evidence: `go test -count=1 -v ./internal/google -run TestAuth`: all 10 cases pass (a relative `--client` is saved as an absolute path and refreshes from another directory; a malformed token file is `not configured`, not a local failure; a refused consent returns `access was not granted; start again`; a 503 refresh is retried once and gives `AT-2` after 2 refreshes). `go test -count=1 ./...`, `go vet ./...`, `golangci-lint run`: 0 issues; `govulncheck ./...`: no vulnerabilities. Built binary with a garbage token file and no keys: three `not configured` files and `run.json`, exit 0.
- [x] T18 `internal/crux/crux_test.go`, `internal/google/auth_test.go` - failing cases: all-devices data with four PHONE 503s and a DESKTOP 404 keeps ALL, records PHONE as an `http 503` gap and still asks for DESKTOP; a code exchange Google refuses does not tell the browser it is signed in; `go test ./internal/crux ./internal/google` fails on each (AC-01, AC-03)
      Evidence: `go test -count=1 ./internal/crux ./internal/google`: the CrUX case fails with `export: http 503, want ok because ALL has data`; the sign-in case fails with browser page `"searchlens is signed in. You can close this tab.\n"` after a refused exchange.
- [x] T19 `internal/crux/crux.go`, `internal/google/auth.go`, `internal/export/readonly_test.go` - store a failed CrUX view as a gap and keep the source `ok` when any view has data; the browser page sends the user to the terminal for the result; T18 passes and `go test ./...` passes (AC-01, AC-03)
      Evidence: `go test -count=1 ./...`: pass. The CrUX case keeps ALL, records PHONE as an `http 503` gap after 4 requests and still asks DESKTOP once; a refused code exchange shows `Return to the terminal to see whether sign-in finished.` In `TestReadOnly` the redirect case now expects 3 requests, one per CrUX view, since a failed view no longer stops the others; none is followed or retried. `go vet ./...`, `golangci-lint run`: 0 issues; `govulncheck ./...`: no vulnerabilities.
- [x] T20 `internal/export/client_test.go` - a failing test where the server sends a 200 and part of the body, then stalls past the client timeout; the read error, wrapped, gives `network` instead of `timeout`; `go test ./internal/export -run TestReasonBodyTimeout` fails (AC-04)
      Evidence: `go test -count=1 ./internal/export -run TestReasonBodyTimeout`: fails with `reason "network", want timeout` after the server sends a 200 and `{"rows":[`, then stalls past the 50 ms client timeout.
- [x] T21 `internal/export/client.go` - `Reason` gives `timeout` for any wrapped error that reports a timeout; T20 passes and `go test ./...` passes (AC-04)
      Evidence: `go test -count=1 ./...`: pass, including `TestReasonBodyTimeout` (a stalled body now gives `timeout`) and `TestClientErrorsHideURL` (a refused connection still gives `network`). `go vet ./...`, `golangci-lint run`: 0 issues.
- [x] T22 `internal/google/auth_test.go` - a failing `TestAuth` case where the token endpoint answers a refresh with a 200 and part of the body, then stalls past the client timeout; the gap reason is `network` instead of `timeout`; `go test ./internal/google -run TestAuth` fails (AC-04)
      Evidence: `go test -count=1 ./internal/google -run TestAuth/stalls`: fails with `reason = "network", want timeout` when the token endpoint sends a 200 and `{"access_token":`, then stalls past the 50 ms client timeout.
- [x] T23 `internal/google/auth.go` - `tokenErr` keeps a timeout as a timeout, without the raw error text; T22 passes and `go test ./...` passes (AC-04)
      Evidence: `go test -count=1 ./...`: pass, including `TestAuth/a_refresh_that_stalls_mid-body_is_a_timeout`; the 503 retry, invalid_grant and malformed-file cases still give their own reasons. `go vet ./...`, `golangci-lint run`: 0 issues.

## Open Questions

None.

## Deferred

- D-01: A consistent snapshot of a day's detail rows when Google changes them between page requests.
  From: R-1 F-04, stated limit. Verdict: drop, `settled_through` already marks the days Google can still change, and a final day's rows do not change between pages.
- D-02: Two URL-prefix properties whose paths differ only by `/` and `-`, such as `/a/b/` and `/a-b/`, share one output directory name.
  From: R-5 F-01, deferred by the owner's request to close the feature. Verdict: follow-up https://github.com/vhco-pro/searchlens/issues/3

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-09 | R-1 | spec | `f6580d6` | gpt-6.2-sol | procedural | 12 should-fix, 1 nit; advisory |
| 2026-12-09 | R-1 | spec | `cbc2eec` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-2 | implementation | `118d213` | unknown | procedural | AC-02 to AC-07 met; AC-01 and AC-08 not verified; no findings. Requested gpt-6.2-sol; identity not attested, accepted by owner |
| 2026-12-09 | R-3 | implementation | `7cd5252` | unknown | procedural | AC-02 to AC-07 met; AC-01 and AC-08 not verified; 1 should-fix. Requested gpt-6.2-sol; identity not attested |
| 2026-12-09 | R-4 | implementation | `7d737a7` | unknown | procedural | AC-02 to AC-08 met; AC-01 not verified; 1 should-fix. Requested gpt-6.2-sol; identity not attested |
| 2026-12-09 | R-5 | implementation | `5693d10` | unknown | procedural | AC-02 to AC-08 met; AC-01 not verified; 1 should-fix, deferred as D-02. Requested gpt-6.2-sol; identity not attested |

### R-1

TARGET: f6580d6b5d54e7a1bf74995c5d764261a5d39b6b

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Design: Files and Secrets; AC-04 and AC-06; Test Plan: AC-06
EVIDENCE: `search-exports.md:135,147-149,171-177` requires saving the API's error message while forbidding secrets in output. The upstream message can contain request details, and Go's `net/url.Error.Error()` includes the request URL, which carries the Bing or CrUX key. The proof does not require either case.
PROPOSAL: Save a safe reason and the HTTP status when available. Test an upstream message that echoes a fake credential and a transport error containing a keyed URL, and check that neither leaks into files, logs or stderr.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design: Commands and Read-only; AC-01 and AC-07; Test Plan: AC-07
EVIDENCE: `search-exports.md:151-152,178-179` permits only the listed read endpoints. Google's desktop OAuth guide requires `POST https://oauth2.googleapis.com/token` for both code exchange and refresh. A working `auth google` command therefore fails AC-07 as written.
PROPOSAL: List the Google OAuth destinations separately from the read-only data endpoints. Verify scheme, host, method and path for sign-in, refresh, export and inspect, including that credentialed requests do not follow redirects outside the allowlist.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context: Owner summary; Design: Google; AC-02; Test Plan: AC-02
EVIDENCE: `search-exports.md:119-120` sets `settled_through` to `--to` when `first_incomplete_date` is absent. Google's Search Analytics reference says days without data are omitted and the metadata is present only when the range contains incomplete data points. An empty or lagging response can therefore mark an unobserved date as final.
PROPOSAL: Define finality separately from date coverage and never infer coverage from the requested end date. Test an empty response, missing trailing dates with no metadata, and a response whose first incomplete date is the first requested day.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design: Google; AC-02; Test Plan: AC-02
EVIDENCE: `search-exports.md:117-122,165-167,189` promises every returned row and tests two full pages per grouping, including totals. The API returns one totals row per date, documents arbitrary tie ordering, and describes its 50,000-row cap and pagination for one-day queries. Fixed fake pages cannot establish that an offset walk over changing data produced a complete snapshot.
PROPOSAL: Define coverage as what the API exposes, use day-bounded paging for detail or state the limits of range-wide paging, and make suspected truncation or duplicate keys visible. Use realistic totals and detail fixtures, and assert the exact exported keys, capped dates and sitemap entries.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Context: Owner summary; Design: Google authentication and refresh; AC-01 and AC-08; Test Plan: AC-01
EVIDENCE: `search-exports.md:28,39-41,103-107,143-144,188` promises one sign-in but proves only initial authorization. Google's OAuth expiration guide says external projects in Testing issue seven-day refresh tokens for scopes such as `webmasters.readonly`, shorter than the baseline and comparison cycle in issue #168.
PROPOSAL: Document the consent-screen setting, token expiry and how to sign in again. Test a new CLI invocation using an expired access token, both when refresh succeeds and when Google returns `invalid_grant`.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Design: Files and Failure, retry and concurrency; AC-04; Test Plan: AC-04
EVIDENCE: `search-exports.md:135,139-145,171-173,191` requires an HTTP status and API message even when a timeout or transport failure produces neither. The proof has both other sources unconfigured, so it can pass without preserving a successful source export. A 403 also ends the attempt before the 503 retries if both are scripted for one request.
PROPOSAL: Define safe reasons for failures without an HTTP response. Use separate 403, exhausted 503 and transport failure cases with another source configured and succeeding, plus a no-credentials case that proves exit 0.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Context: Owner summary; Design: Files and Failure, retry and concurrency; AC-04; Test Plan: AC-04
EVIDENCE: `search-exports.md:136-145` makes `run.json` the completion marker, but AC-04 and its proof cover upstream failures only. They can pass even if a failed local write leaves a completion marker or the caller cannot distinguish an interrupted write from a completed run with gaps.
PROPOSAL: Require a nonzero exit for directory or file-write failures, with no completion marker until every source file is in place. Prove it by forcing a local write failure and checking that it leaves the previous run untouched.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design: Bing and Files; AC-03; Test Plan: AC-03
EVIDENCE: `search-exports.md:123-125,134,168-169` calls Bing's latest returned date `settled_through` while noting that Bing gives no finality signal. Microsoft documents weekly updates to top-query and top-page statistics. For a historical range, the latest date returned can also be outside the exported range.
PROPOSAL: Report Bing finality as unknown and, if useful, record the latest observed date among retained rows under a separate name. Test a range with no matching rows and a response with newer rows outside the range.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Design: Commands, CrUX and Files; AC-03; Test Plan: AC-03
EVIDENCE: `search-exports.md:108-111,126-134` sends a URL-prefix property unchanged as the CrUX origin. Search Console permits prefixes such as `https://example.com/pets/`, while CrUX origins have no path. CrUX also returns its current 28-day window, regardless of the requested export dates.
PROPOSAL: Derive a valid origin from the property, validate explicit overrides and record the effective origin and collection period separately from `--from` and `--to`. Test a path-based property and a historical export range.

FINDING: F-10
KIND: judgement
SEVERITY: should-fix
WHERE: Context: Owner summary; Design: CrUX and Files; AC-03 and AC-04; Test Plan: AC-03
EVIDENCE: `search-exports.md:126-128,132-136,168-173` treats a CrUX 404 as no data for the origin and requires all three views when configured. Google's CrUX guide says a form-factor query can return not found even when the aggregate exists, because the narrower sample is smaller.
PROPOSAL: Specify how the file preserves successful views alongside a missing form factor and how the manifest and exit code represent that result. Test an aggregate and phone success with a desktop 404.

FINDING: F-11
KIND: factual
SEVERITY: should-fix
WHERE: Design: Failure, retry and concurrency; AC-05; Test Plan: AC-05
EVIDENCE: `search-exports.md:139-142` both retries 429s and says inspection stops on a 429, without saying which rule wins. The proof describes a success and a 429 but does not require another URL, so it need not show that the remaining URL was skipped and reported as a gap.
PROPOSAL: Say when inspection stops after a quota response. Use at least three URLs and assert that the first result survives, the quota-failing URL has a gap and the final URL has a gap without being requested.

FINDING: F-12
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter: covers; Scope: CI; AC-08; Test Plan: AC-08; Open Questions: Q2
EVIDENCE: `search-exports.md:90-91,180-182,195,219-225` offers a private local-CI path but requires a passing workflow on the feature tip for either choice. The pinned delivery convention requires a full local check and a versioned hook for private repositories, with hosted checks run on request by default. The current repository is private.
PROPOSAL: Make AC-08 and its proof conditional on the visibility decision. Include the local check, hook setup and verification rung if private, and add their files, the local instructions and the lint configuration to `covers` as applicable.

FINDING: F-13
KIND: factual
SEVERITY: nit
WHERE: Context: Owner summary and Background
EVIDENCE: `search-exports.md:25,63-65` describes burns-gsc as one squashed commit with eight stars. The GitHub commits endpoint returned five distinct commits dated before the reviewed commit, and repository metadata showed 29 stars.
PROPOSAL: Drop the volatile counts or date and pin the comparison, and keep the verified difference that matters here: the upstream tool includes write operations.

### R-2

TARGET: 118d213cee297c4ece63aa737f03932842fb6bcf

CRITERION: AC-01 `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly` scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory. A later run refreshes an expired access token, and a refresh answered with `invalid_grant` gives the `sign-in expired` gap and tells the user to sign in again.
VERDICT: not verified
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestAuth` and `TestNoSecrets`, covering scope, PKCE, state rejection, permissions, refresh, and the expired-sign-in gap and hint. The Test Plan also requires the owner to sign in and export against a real property. This review did not contact Google.

CRITERION: AC-02 `searchlens export` writes a new run directory whose `google.json` holds the totals rows, every row of the two detail groupings for each day across all pages, `settled_through` set only from what Google returned, `row_cap_reached` with the capped days, and the sitemaps list.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestExport`, covering the finality cases, full-page offsets, empty terminating pages, the capped day, and sitemaps. An independent CLI test with local fakes verified a new dated directory and the actual `google.json` contents, including each detail row across two days and both groupings.

CRITERION: AC-03 With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range, `finality: unknown` and `latest_date`. With `CRUX_API_KEY` set, `crux.json` holds the effective origin and each view's metrics or `no_data`, with its collection period.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed the Bing and CrUX tests, including empty Bing ranges and CrUX partial failures. An independent CLI test with local fakes verified `bing.json` excluded newer rows and that `crux.json` kept the derived origin, metrics, and upstream collection period alongside a desktop `no_data` view.

CRITERION: AC-04 A source without credentials is a `gap` with reason `not configured`. A source that fails is a `gap` with one of the fixed reasons. The other sources still write, `run.json` lists every status, and the exit code follows Design. A failed local write leaves no `run.json` and exits 1.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestGaps`, covering 403, exhausted 503 retries, timeout, continued writes, manifest statuses, and the no-credentials exit code. An independent CLI test forced `google.json` replacement to fail after directory creation. The command returned 1 and left no `run.json`.

CRITERION: AC-05 `searchlens inspect` writes `inspect.json` with each URL's returned index status. After a 429, that URL and every later one is a `quota` gap, and the later ones are never requested.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestInspect`. An independent CLI test with a local fake observed exactly two requests for three URLs. `inspect.json` retained the first index status and recorded `quota` gaps for the second and third URLs.

CRITERION: AC-06 No file in a run directory, log line or error message contains the access token, refresh token, client secret or an API key, including when an API error or a request error contains them.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestNoSecrets` and the refused-consent case in `TestAuth`. The tests found no fake credentials in the eight run files, run log, or consent error after upstream errors echoed credentials and the Bing transport error included its keyed URL. I checked that the CLI sends the run log to stderr.

CRITERION: AC-07 Every request searchlens sends matches a method, scheme, host and path in the Design endpoint list, and a redirect is never followed.
VERDICT: met
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestReadOnly` and `TestClientRedirectNotFollowed`. The recording transport saw every listed endpoint across sign-in, refresh, export and inspect, no request outside the list, and no request to the redirect destination. All requests were handled by local fakes.

CRITERION: AC-08 The CI workflow in Design runs and passes, and the README explains creating the OAuth desktop client, the consent screen's seven-day expiry in Testing and how to sign in again, the environment variables and each command.
VERDICT: not verified
EVIDENCE: At TARGET, I read the README and verified all listed instructions. `actionlint -no-color .github/workflows/ci.yml`, `go vet ./...`, `go test -count=1 -v ./...`, and `golangci-lint run` passed locally. No local vulnerability database was available, and the no-remote restriction prevented observing a hosted CI run for this commit.

### R-3

TARGET: 7cd5252c58cfaf801e866497cc9c73aa3f4b8988

CRITERION: AC-01 `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly` scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory. A later run refreshes an expired access token, and a refresh answered with `invalid_grant` gives the `sign-in expired` gap and tells the user to sign in again.
VERDICT: not verified
EVIDENCE: `go test -count=1 -v ./...` at TARGET passed `TestAuth` and `TestNoSecrets`, covering scope, PKCE, state rejection, permissions, refresh, and the expired-sign-in gap and hint. The Test Plan also calls for the owner to sign in and export against a real property. I ran only local fakes.

CRITERION: AC-02 `searchlens export` writes a new run directory whose `google.json` holds the totals rows, every row of the two detail groupings for each day across all pages, `settled_through` set only from what Google returned, `row_cap_reached` with the capped days, and the sitemaps list.
VERDICT: met
EVIDENCE: At TARGET, `TestExport` passed all finality cases. An independent CLI test with a fake transport verified the new run directory and checked the `google.json` totals, all 50,006 detail rows across both groupings and days, finality, the capped day, and sitemaps. No live Google requests were sent.

CRITERION: AC-03 With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range, `finality: unknown` and `latest_date`. With `CRUX_API_KEY` set, `crux.json` holds the effective origin and each view's metrics or `no_data`, with its collection period.
VERDICT: met
EVIDENCE: At TARGET, the Bing and CrUX package tests passed. An independent CLI test with a fake transport verified that `bing.json` kept only the in-range query and page rows and recorded unknown finality and the latest retained date. `crux.json` kept the derived origin, both successful views with their upstream collection periods, and a desktop `no_data` view.

CRITERION: AC-04 A source without credentials is a `gap` with reason `not configured`. A source that fails is a `gap` with one of the fixed reasons. The other sources still write, `run.json` lists every status, and the exit code follows Design. A failed local write leaves no `run.json` and exits 1.
VERDICT: met
EVIDENCE: At TARGET, `TestGaps` passed the missing-credentials, 403, exhausted 503 retries, timeout, manifest, and exit-code checks. An independent CLI test with fake upstream failures confirmed that CrUX still wrote and the manifest listed all three sources. Blocking replacement of `google.json` after creating the run directory returned 1 and left no `run.json`.

CRITERION: AC-05 `searchlens inspect` writes `inspect.json` with each URL's returned index status. After a 429, that URL and every later one is a `quota` gap, and the later ones are never requested.
VERDICT: met
EVIDENCE: At TARGET, `TestInspect` passed. An independent CLI test with three URLs and a fake transport observed exactly two requests. The resulting `inspect.json` preserved the first index status and recorded `quota` gaps for the second and third URLs.

CRITERION: AC-06 No file in a run directory, log line or error message contains the access token, refresh token, client secret or an API key, including when an API error or a request error contains them.
VERDICT: met
EVIDENCE: At TARGET, `TestNoSecrets` and the consent-error case in `TestAuth` passed. The checks found no fake credentials in the eight output files, run log, or consent error after upstream errors echoed credentials and a Bing transport error contained its keyed URL. An independent CLI test also checked the files and stderr with fake credentials.

CRITERION: AC-07 Every request searchlens sends matches a method, scheme, host and path in the Design endpoint list, and a redirect is never followed.
VERDICT: met
EVIDENCE: At TARGET, `TestReadOnly` observed every listed endpoint across sign-in, refresh, export and inspect, with no request outside the list. `TestClientRedirectNotFollowed` and an independent CLI test confirmed that 302 responses did not send a request to the redirect destination. All requests used fakes.

CRITERION: AC-08 The CI workflow in Design runs and passes, and the README explains creating the OAuth desktop client, the consent screen's seven-day expiry in Testing and how to sign in again, the environment variables and each command.
VERDICT: not verified
EVIDENCE: At TARGET, `README.md:19-101` covers every required instruction; `go test`, `go vet`, and `golangci-lint run` passed locally. `gh run view` confirmed all four checks passed on push run 48412865230 and pull request run 48412870990 at `d875626`, the last pushed tip. Only the feature plan differs, but `gh run list --commit` returned no hosted run for TARGET, as required by the Test Plan's tip check.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: `internal/export/client.go:39-59`; `internal/google/export.go:59-66`
EVIDENCE: An independent test at TARGET flushed HTTP 200 headers and a partial Search Analytics response, then stalled. The body read returned an error whose `Timeout()` was true, but the gap reason was `network`. The existing timeout case stalls before headers arrive.
PROPOSAL: Classify wrapped response-body deadline errors as `timeout` without exposing raw error text. Add a test that stalls after flushing the headers.

### R-4

TARGET: 7d737a792ad98e62578311faa7c342e36d3b5232

CRITERION: AC-01 `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly` scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory. A later run refreshes an expired access token, and a refresh answered with `invalid_grant` gives the `sign-in expired` gap and tells the user to sign in again.
VERDICT: not verified
EVIDENCE: At TARGET, `go test -count=1 -v ./...` passed the fake OAuth tests for scope, PKCE, state rejection, permissions, refresh and `invalid_grant`. An independent CLI check confirmed the gap and sign-in hint. The Test Plan also requires the owner to sign in and export against a real Google property. I ran only local fakes.

CRITERION: AC-02 `searchlens export` writes a new run directory whose `google.json` holds the totals rows, every row of the two detail groupings for each day across all pages, `settled_through` set only from what Google returned, `row_cap_reached` with the capped days, and the sitemaps list.
VERDICT: met
EVIDENCE: At TARGET, `TestExport` passed the finality, paging, row cap and sitemap checks. An independent CLI test with local fakes read the new `google.json` and checked the totals, all 50,003 detail rows across both groupings and days, finality, the capped day and the sitemap.

CRITERION: AC-03 With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range, `finality: unknown` and `latest_date`. With `CRUX_API_KEY` set, `crux.json` holds the effective origin and each view's metrics or `no_data`, with its collection period.
VERDICT: met
EVIDENCE: At TARGET, the Bing and CrUX package tests passed. An independent CLI test with local fakes verified that `bing.json` kept only the in-range query and page rows and recorded unknown finality and the latest retained date. `crux.json` held the derived origin, all-device and phone metrics with their upstream collection periods, and a desktop `no_data` view.

CRITERION: AC-04 A source without credentials is a `gap` with reason `not configured`. A source that fails is a `gap` with one of the fixed reasons. The other sources still write, `run.json` lists every status, and the exit code follows Design. A failed local write leaves no `run.json` and exits 1.
VERDICT: met
EVIDENCE: At TARGET, `TestGaps` and `TestReasonBodyTimeout` passed, covering missing credentials, 403, exhausted 503 retries, timeouts, continued writes, manifest statuses and exit codes. Independent CLI checks with fakes confirmed exit 0 for an all-404 CrUX run with the other sources unconfigured. Forcing the Bing file write to fail after the Google file was written returned 1 and left no `run.json`.

CRITERION: AC-05 `searchlens inspect` writes `inspect.json` with each URL's returned index status. After a 429, that URL and every later one is a `quota` gap, and the later ones are never requested.
VERDICT: met
EVIDENCE: At TARGET, `TestInspect` passed. An independent CLI test with three URLs and a local fake observed exactly two requests. The resulting `inspect.json` preserved the first index status and recorded `quota` gaps for the second and third URLs.

CRITERION: AC-06 No file in a run directory, log line or error message contains the access token, refresh token, client secret or an API key, including when an API error or a request error contains them.
VERDICT: met
EVIDENCE: At TARGET, `TestNoSecrets` and the refused-consent case in `TestAuth` passed. An independent CLI test found none of the five fake credentials in stdout, stderr or eight export files after API errors echoed credentials and a Bing transport error included its keyed URL.

CRITERION: AC-07 Every request searchlens sends matches a method, scheme, host and path in the Design endpoint list, and a redirect is never followed.
VERDICT: met
EVIDENCE: At TARGET, `TestReadOnly` recorded all listed endpoints across sign-in, refresh, export and inspect, with no request outside the list. Its redirect case and `TestClientRedirectNotFollowed` confirmed that HTTP 302 responses did not send a request to the redirect destination. All requests used local fakes.

CRITERION: AC-08 The CI workflow in Design runs and passes, and the README explains creating the OAuth desktop client, the consent screen's seven-day expiry in Testing and how to sign in again, the environment variables and each command.
VERDICT: met
EVIDENCE: `gh run list` and `gh run view` confirmed that push run 48414113194 and pull request run 48414123042 both passed at TARGET. Vet, tests, lint and govulncheck succeeded in both runs. `README.md:19-101` covers the desktop client, Testing expiry, signing in again, both environment variables and all three commands.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: `internal/google/auth.go:99-110,242-255`
EVIDENCE: At TARGET, an independent test refreshed an expired token against a local fake that flushed HTTP 200 and a partial token response, then stalled past the client timeout. The export exited 1 and recorded the fixed reason `network` instead of `timeout`. The refresh error sanitizer discards the timeout before the shared classifier sees it.
PROPOSAL: Preserve the timeout classification when sanitizing OAuth errors, without retaining raw error text. Add a refresh test that stalls after sending the headers.

### R-5

TARGET: 5693d104d71a9de97c1cd36d9aa93cc8f6e41ada

CRITERION: AC-01 `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly` scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory. A later run refreshes an expired access token, and a refresh answered with `invalid_grant` gives the `sign-in expired` gap and tells the user to sign in again.
VERDICT: not verified
EVIDENCE: `go test -mod=readonly -count=1 -v ./...` at TARGET passed `TestAuth` and `TestNoSecrets`, covering scope, PKCE, state rejection, file modes, refresh, and the expired-sign-in gap and hint. The Test Plan also requires the owner to sign in and export against a real property. This review used only local fakes.

CRITERION: AC-02 `searchlens export` writes a new run directory whose `google.json` holds the totals rows, every row of the two detail groupings for each day across all pages, `settled_through` set only from what Google returned, `row_cap_reached` with the capped days, and the sitemaps list.
VERDICT: met
EVIDENCE: `TestExport` and an independent `go test` CLI check passed at TARGET. The CLI wrote a new dated directory. Its `google.json` contained the totals, all 50,009 detail rows across both groupings and days, the upstream-derived final date, the capped day, and the sitemaps list. The checks used local fakes.

CRITERION: AC-03 With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range, `finality: unknown` and `latest_date`. With `CRUX_API_KEY` set, `crux.json` holds the effective origin and each view's metrics or `no_data`, with its collection period.
VERDICT: met
EVIDENCE: The Bing and CrUX package tests and an independent `go test` CLI check passed at TARGET. With fake environment keys, `bing.json` kept only in-range query and page rows, reported unknown finality, and recorded the latest retained date. `crux.json` held the derived origin, both successful views with their upstream collection periods, and a desktop `no_data` view. No live APIs were called.

CRITERION: AC-04 A source without credentials is a `gap` with reason `not configured`. A source that fails is a `gap` with one of the fixed reasons. The other sources still write, `run.json` lists every status, and the exit code follows Design. A failed local write leaves no `run.json` and exits 1.
VERDICT: met
EVIDENCE: `TestGaps`, `TestReasonBodyTimeout`, and the stalled-refresh case in `TestAuth` passed at TARGET. An independent `go test` CLI check confirmed that CrUX still wrote and the manifest listed all three statuses after a Google failure. Blocking the `google.json` rename after directory creation returned 1 and left no `run.json`. The checks used local fakes.

CRITERION: AC-05 `searchlens inspect` writes `inspect.json` with each URL's returned index status. After a 429, that URL and every later one is a `quota` gap, and the later ones are never requested.
VERDICT: met
EVIDENCE: `TestInspect` and an independent `go test` CLI check passed at TARGET. With three URLs and a fake transport, the CLI made exactly two requests. `inspect.json` retained the first index status and recorded `quota` gaps for the second and third URLs.

CRITERION: AC-06 No file in a run directory, log line or error message contains the access token, refresh token, client secret or an API key, including when an API error or a request error contains them.
VERDICT: met
EVIDENCE: `TestNoSecrets` and the refused-consent case in `TestAuth` passed at TARGET. Fake credentials echoed in API errors, a keyed Bing URL in a transport error, and a secret in a consent error were absent from the eight run files, captured log, and sign-in error. Source inspection confirmed that the CLI sends the run log to stderr.

CRITERION: AC-07 Every request searchlens sends matches a method, scheme, host and path in the Design endpoint list, and a redirect is never followed.
VERDICT: met
EVIDENCE: `TestReadOnly` and `TestClientRedirectNotFollowed` passed at TARGET. The recording transport saw every listed endpoint across sign-in, refresh, export and inspect, with no request outside the list and none to the redirect destination. All responses came from local fakes.

CRITERION: AC-08 The CI workflow in Design runs and passes, and the README explains creating the OAuth desktop client, the consent screen's seven-day expiry in Testing and how to sign in again, the environment variables and each command.
VERDICT: met
EVIDENCE: `gh run view` confirmed test, vet, lint, and govulncheck passed in push run 48414966047 and pull request run 48414979086 at TARGET. The README covers desktop OAuth setup, Testing expiry, signing in again, both environment variables, and all three commands.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: `internal/export/run.go:44-48,62-69`
EVIDENCE: An independent Go test at TARGET showed that `https://example.com/a/b/` and `https://example.com/a-b/` both produce `https-example.com-a-b`. Exports for the two properties share an output parent, so choosing the latest run from that parent can select the wrong property.
PROPOSAL: Add a stable identifier derived from the full property to the readable slug, and test that distinct URL prefixes get separate output parents.

## Sources

- [Search Analytics: query](https://developers.google.com/webmaster-tools/v1/searchanalytics/query): request fields, `dataState`, `metadata.first_incomplete_date`, Pacific dates, row limits and scopes.
- [Getting your performance data](https://developers.google.com/webmaster-tools/v1/how-tos/all-your-data): paging by 25,000 rows and the 50,000-row daily cap.
- [Usage limits](https://developers.google.com/webmaster-tools/limits): URL Inspection allows 2,000 queries a day per site.
- [URL Inspection: index.inspect](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect): request, response and scopes.
- [Sitemaps: list](https://developers.google.com/webmaster-tools/v1/sitemaps/list): the sitemaps list endpoint.
- [Using OAuth 2.0 to access Google APIs](https://developers.google.com/identity/protocols/oauth2): seven-day refresh tokens for an external consent screen in Testing.
- [Using the CrUX API](https://developer.chrome.com/docs/crux/guides/crux-api): the 404 response, and more frequent not-found errors for narrower queries such as one form factor.
- [Bing GetQueryStats](https://learn.microsoft.com/en-us/dotnet/api/microsoft.bing.webmaster.api.interfaces.iwebmasterapi.getquerystats): JSON endpoint, API key and weekly updates.
- [CrUX API](https://developer.chrome.com/docs/crux/api): API key, origin and URL records, form factors.
- [burns-gsc](https://github.com/burnszilla/burns-gsc): the third-party tool this replaces.
