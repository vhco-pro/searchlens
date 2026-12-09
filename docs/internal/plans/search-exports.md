---
status: draft
status_description: "Being written; not yet reviewed."
issue: null
goal: "One command saves a site's Search Console, Bing Webmaster and CrUX data as dated read-only JSON files that say which days are final."
covers:
  - cmd/
  - internal/
  - .github/workflows/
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
the same pages. burns-gsc does this, but it is a day old, one squashed commit, and ships write tools. This
feature builds the read part ourselves, small.

What you get: `searchlens auth google` signs in once with your own Google OAuth desktop client, read-only
scope. `searchlens export` writes one new directory per run with `google.json`, `bing.json` and
`crux.json`, plus `run.json` written last. Google data comes in three groupings (daily totals, by page, by
page and query) and carries `settled_through`, the last day Google has finished counting. A source without
credentials, or one that fails, is written as a gap with the reason, never as zeros. `searchlens inspect`
saves URL Inspection results for named pages.

Left out: GA4, any write call (sitemap submit, Indexing API, Bing URL submit), analysis and reports,
country and device splits, image or video search, a hosted mode, release binaries and a container. You
install it with `go install`. Wiring it into vh-adlc is later work under #168.

Defaults and risks: the Google token lives in your user config directory with mode 0600; Bing and CrUX
keys come from environment variables. Tests use local fakes only, so a live sign-in is a step you run once
by hand.

Two decisions are yours: whether it also runs as an MCP server, and whether the repository is public or
private. Private means CI runs on your machine through a pre-commit hook.

Nothing has been built or reviewed yet. Accepting this authorizes the implementation on a feature branch
in this repository; pushing, opening a PR and merging each still need your request.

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
every time. The other ready-made option, burns-gsc, was created on 2026-12-08, has one commit and 8 stars
(`gh repo view burnszilla/burns-gsc`), runs about 9,600 lines of JavaScript, and includes write tools such
as `lib/indexing.mjs` (736 lines). This feature keeps only the read calls.

What the APIs give, from their references (Sources):

- Search Analytics `query` takes a date range, dimensions including `date`, `page` and `query`, `rowLimit`
  up to 25,000 and a `startRow` offset. With `dataState: all` and the `date` dimension it returns
  `metadata.first_incomplete_date`, after which values "may still change noticeably". Dates are in
  Pacific time. The method exposes at most 50,000 rows per day per search type, and grouping by page or
  query drops some data.
- URL Inspection `index:inspect` returns the indexed status of one URL. Both methods accept the
  `webmasters.readonly` scope.
- Bing `GetQueryStats` and `GetPageStats` take `siteUrl` and an API key; Microsoft says the data updates
  weekly.
- CrUX `records:queryRecord` needs an API key and returns metrics for an origin or URL, optionally per form
  factor.

## Scope

In scope:

- A Go module `github.com/vhco-pro/searchlens` with one binary, `searchlens`, and three commands: `auth
  google`, `export` and `inspect`.
- Google Search Console reads: Search Analytics for search type `web`, the sitemaps list and URL
  Inspection.
- Bing Webmaster query and page statistics, and CrUX origin metrics.
- A CI workflow that runs the checks below, replacing the template's release workflow, Dockerfile,
  GoReleaser and GitVersion files.
- A README with setup and usage.

Out of scope, by name: GA4; every write call, including sitemap submission, the Indexing API and Bing URL
submission; analysis such as decay, cannibalization or reports; country, device and search appearance
splits; search types other than `web`; a hosted or multi-user mode; release binaries, Homebrew and
containers; and changes to vh-adlc.

## Design

**Commands.**

- `searchlens auth google --client <file>` reads the user's OAuth desktop client JSON, runs the
  loopback-redirect flow with PKCE and a random `state` on `127.0.0.1`, requests only
  `https://www.googleapis.com/auth/webmasters.readonly`, and saves the token to
  `<os.UserConfigDir>/searchlens/google-token.json`, directory mode 0700 and file mode 0600. The client
  file path is stored next to it so later runs can refresh the token; the file itself is not copied.
- `searchlens export --site <property> --from <date> --to <date> [--out <dir>] [--bing-site <url>]
  [--origin <url>]` writes a new run directory `<out>/<site slug>/<UTC timestamp>/`. `--out` defaults to
  `exports`. For an `sc-domain:example.com` property, `--bing-site` defaults to `https://example.com/` and
  `--origin` to `https://example.com`; for a URL-prefix property, both default to that URL.
- `searchlens inspect --site <property> --url <url> [--url ...] [--out <dir>]` writes `inspect.json` in a
  new run directory.

**Sources.** Each source runs on its own; one failing never stops the others.

- Google. Three Search Analytics requests, each with `type: web`, `dataState: all` and paged by 25,000
  rows until a page comes back empty: dimensions `date` (totals), `date,page` and `date,page,query`. From
  the totals request, `settled_through` is the day before `metadata.first_incomplete_date`, or `--to` when
  that field is absent. Any date in a grouping with 50,000 rows sets `row_cap_reached` with those dates.
  The file states that page and query groupings omit some data, so their sums can be lower than the
  totals. It also holds the property's sitemaps list.
- Bing, when `BING_API_KEY` is set. `GetQueryStats` and `GetPageStats` through the JSON endpoint on
  `ssl.bing.com`, keeping rows dated inside the range. `settled_through` is the latest date Bing returned,
  with a note that Bing updates weekly and gives no finality signal.
- CrUX, when `CRUX_API_KEY` is set. `records:queryRecord` for the origin, once for all devices and once
  each for `PHONE` and `DESKTOP`, keeping the response's collection period. A 404 means CrUX has no data
  for that origin and is recorded as a gap with that reason.
- Inspect. One `index:inspect` call per URL, keeping verdict, coverage state, robots and indexing state,
  last crawl time and canonicals as returned.

**Files.** Every file has `schema_version: 1`, `source`, `site`, the requested range and settings,
`fetched_at` in UTC, and `status` of `ok` or `gap`. An `ok` file holds the rows with the API's own field
names and values, `settled_through` where the source has one, and `timezone` (`America/Los_Angeles` for
Google). A `gap` file holds `reason`: `not configured`, or the HTTP status and the API's error message. A
missing number is never written as zero. `run.json` is written last and lists each source's status, so a
directory without it is an interrupted run.

**Failure, retry and concurrency.** Requests use a context with a 30-second timeout. A 429 or 5xx is
retried at most three times with backoff; after that the source becomes a gap. URL Inspection's quota is
2,000 calls a day per property; on a 429 the remaining URLs are written as gaps. Every file is written to a
temporary name and renamed. The run directory is created with `os.Mkdir`, so two runs in the same second
fail rather than mix files; the second run reports the clash and exits non-zero. A token refresh writes the
token file the same way, and Google refresh tokens survive concurrent use. The exit code is 0 when every
source is `ok` or `not configured`, and 1 when any source failed.

**Secrets.** Tokens, the client secret and API keys never appear in files under the run directory, in
logs or in error messages. Bing and CrUX keys travel in the request URL, so a request URL is never logged
or saved.

**Read-only.** The code calls only the read endpoints named above. There is no flag, command or code path
for a write call.

**Upgrade and rollback.** This is the first version. Later versions bump `schema_version` when a file's
shape changes; a reader checks it.

**Layout.** `cmd/searchlens/main.go` does the wiring; `internal/google`, `internal/bing`, `internal/crux`
and `internal/export` hold the logic. Dependencies: `golang.org/x/oauth2` for the sign-in and refresh, and
the standard library for HTTP and JSON. No Google API client library.

## Acceptance Criteria

- [ ] AC-01: `searchlens auth google --client <file>` asks Google only for the `webmasters.readonly`
  scope, uses PKCE and a checked `state`, and saves the token with mode 0600 in a 0700 directory.
- [ ] AC-02: `searchlens export` writes a new run directory whose `google.json` holds every row of the
  three groupings across all pages of results, `settled_through` set from
  `metadata.first_incomplete_date`, `row_cap_reached` with the capped dates, and the sitemaps list.
- [ ] AC-03: With `BING_API_KEY` set, `bing.json` holds the query and page statistics inside the range and
  their `settled_through`. With `CRUX_API_KEY` set, `crux.json` holds the origin metrics for all devices,
  phone and desktop with their collection period.
- [ ] AC-04: A source without credentials is a `gap` file with reason `not configured`. A source that
  fails after retries is a `gap` file with its HTTP status and the API's message. The other sources still
  write, `run.json` lists every status, and the exit code is 1 only when a source failed.
- [ ] AC-05: `searchlens inspect` writes `inspect.json` with each URL's returned index status, and records
  URLs left after a quota error as gaps.
- [ ] AC-06: No file in a run directory, log line or error message contains the access token, refresh
  token, client secret or an API key.
- [ ] AC-07: Every request searchlens sends goes to one of the read endpoints in Design; no command sends
  any other request.
- [ ] AC-08: The CI workflow runs `go test ./...`, `go vet ./...`, `golangci-lint run` and
  `govulncheck ./...` and passes, and the README explains creating the OAuth desktop client, the
  environment variables and each command.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | `go test ./internal/google -run TestAuth`: an `httptest` fake authorization and token endpoint checks the scope list, the PKCE challenge and a mismatched `state` refusal, then the test stats the token file and directory modes. Once, by hand: the owner signs in against a real property and runs one export. |
| AC-02 | `go test ./internal/google -run TestExport`: a fake Search Analytics server returns two full pages and an empty one per grouping, a `first_incomplete_date`, and one date with 50,000 rows; the test reads `google.json`. |
| AC-03 | `go test ./internal/bing ./internal/crux`: fakes return rows inside and outside the range in Bing's `/Date(...)/` format, and CrUX responses for each form factor; the tests read the files. |
| AC-04 | `go test ./internal/export -run TestGaps`: no Bing or CrUX key set, Google returns 403, then 503 four times; the test checks each gap file, `run.json` and the exit code. |
| AC-05 | `go test ./internal/google -run TestInspect`: the fake returns a result for the first URL and 429 for the second. |
| AC-06 | `go test ./internal/export -run TestNoSecrets`: a full run with fake secrets, including a failing request, then a search of every output file and the captured log and error text for each secret. |
| AC-07 | `go test ./... -run TestReadOnly`: every fake server records each request, and the test checks the method and path of all of them against the read endpoint list. |
| AC-08 | The CI run on the feature branch's last commit, and a reading of the README. |

## Tasks

None yet; written once the document is planned.

## Open Questions

### Q1: Should searchlens also run as an MCP server?

**Recommendation:** A. Agents already run commands and read files, and #168 wants saved exports.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Command only** | One way in; exports stay the record | An agent runs the command and reads the JSON |
| **B. Command plus `searchlens mcp`** | Agents can query live through tools | The MCP SDK dependency and a second interface to test |

**Why this is yours:** burns-gsc is an MCP server, and you asked for something that does the same.

### Q2: Should the repository be public or private?

**Recommendation:** A. CI stays on GitHub for free, and `go install` works without extra Go settings. The
code holds no secrets.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Public** | Hosted CI, plain `go install`, an open tool like stackgraph | The code is visible to everyone |
| **B. Private** | The code stays yours alone | CI runs locally through a `make verify` command and a pre-commit hook, and `go install` needs `GOPRIVATE` |

**Why this is yours:** visibility is an owner decision, and the repository was created private until you
choose.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-09 | R-1 | spec | `f6580d6` | gpt-6.2-sol | procedural | 12 should-fix, 1 nit; advisory |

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

## Sources

- [Search Analytics: query](https://developers.google.com/webmaster-tools/v1/searchanalytics/query): request fields, `dataState`, `metadata.first_incomplete_date`, Pacific dates, row limits and scopes.
- [Getting your performance data](https://developers.google.com/webmaster-tools/v1/how-tos/all-your-data): paging by 25,000 rows and the 50,000-row daily cap.
- [Usage limits](https://developers.google.com/webmaster-tools/limits): URL Inspection allows 2,000 queries a day per site.
- [URL Inspection: index.inspect](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect): request, response and scopes.
- [Bing GetQueryStats](https://learn.microsoft.com/en-us/dotnet/api/microsoft.bing.webmaster.api.interfaces.iwebmasterapi.getquerystats): JSON endpoint, API key and weekly updates.
- [CrUX API](https://developer.chrome.com/docs/crux/api): API key, origin and URL records, form factors.
- [burns-gsc](https://github.com/burnszilla/burns-gsc): the third-party tool this replaces.
