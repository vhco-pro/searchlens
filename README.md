# searchlens

searchlens saves a site's search data as dated JSON files. It reads Google Search Console, Bing
Webmaster Tools and the Chrome UX Report (CrUX), and it only reads: it has no command that submits,
changes or deletes anything.

Each run writes a new directory, `<out>/<site slug>/<UTC timestamp>/`, with one file per source and
`run.json` written last. A source without credentials, or one that fails, is written as a gap with a short
fixed reason (`not configured`, `sign-in expired`, `http <status>`, `quota`, `timeout`, `network` or `no
CrUX data`). A gap never holds zeros or the API's error text. A directory without `run.json` is an
incomplete run.

## Install

```sh
go install github.com/vhco-pro/searchlens/cmd/searchlens@latest
```

## Set up Google Search Console

searchlens signs in with your own OAuth client, so nothing passes through a third party.

1. In the [Google Cloud console](https://console.cloud.google.com/), pick or create a project and enable
   the **Google Search Console API**.
2. Under **Google Auth Platform**, configure the consent screen. An External app in **Testing** is
   enough; add your own Google account as a test user. The only scope searchlens asks for is
   `https://www.googleapis.com/auth/webmasters.readonly`.
3. Under **Clients**, create an OAuth client of type **Desktop app** and download its JSON file. Keep the
   file private; it holds the client secret.
4. Sign in:

   ```sh
   searchlens auth google --client ~/path/to/client_secret.json
   ```

   searchlens opens Google's consent page in your browser (or prints the link) and waits for the redirect
   on `127.0.0.1`. It saves the token in your user config directory, for example
   `~/.config/searchlens/google-token.json` on Linux, readable only by you. The client file stays where
   it is; searchlens records its path to refresh the token later.

**Seven-day expiry.** While the consent screen's publishing status is **Testing**, Google lets a refresh
token live for seven days. After that, the Google source is a gap with reason `sign-in expired` and the
run tells you to sign in again. Run the same `searchlens auth google --client <file>` command. Setting the
app to **In production** lifts the seven-day limit, though Google may then show an unverified-app warning
on the consent page.

## Set up Bing and CrUX

Both use API keys from environment variables. Leave a key unset and that source is a `not configured` gap.

| Variable | Where to get it |
| --- | --- |
| `BING_API_KEY` | Bing Webmaster Tools, **Settings**, **API access**, **API Key**. |
| `CRUX_API_KEY` | A Google Cloud API key with the **Chrome UX Report API** enabled. |

## Commands

### `searchlens auth google --client <file>`

Signs in to Google as described above.

### `searchlens export`

```sh
searchlens export --site sc-domain:example.com --from 2026-11-01 --to 2026-11-30
```

| Flag | Meaning |
| --- | --- |
| `--site` | Search Console property: `sc-domain:example.com` or a URL prefix such as `https://example.com/pets/`. |
| `--from`, `--to` | First and last day, `YYYY-MM-DD`. |
| `--out` | Output directory. Default `exports`. |
| `--bing-site` | Bing site URL. Default `https://example.com/` for a domain property, or the property URL. |
| `--origin` | CrUX origin. Default the property's scheme and host, such as `https://example.com`. An origin with a path, query or fragment is refused. |

It writes:

- `google.json`: daily totals, the `date,page` and `date,page,query` groupings fetched one day at a time,
  the sitemaps list and `timezone` (`America/Los_Angeles`, Google's reporting day). `settled_through` is
  the last day Google has finished counting, taken only from what Google returned; later days may still
  change. `row_cap_reached` lists days where a grouping reached Google's 50,000-row limit. Page and query
  groupings leave out some data, so their sums can be lower than the totals.
- `bing.json`: query and page statistics dated inside the range, `finality: unknown` (Bing updates weekly
  and does not say which days are final) and `latest_date`.
- `crux.json`: the origin's all-devices, phone and desktop views. CrUX always covers its own last 28 days,
  recorded per view as `collectionPeriod`, whatever `--from` and `--to` say. A view without data is
  `no_data`, and a view that fails is a gap with its reason.
- `run.json`: each source's status and reason.

A 429 or 5xx is retried up to three times. The exit code is 0 when every source is `ok`, `not configured`
or `no CrUX data`, and 1 otherwise.

### `searchlens inspect`

```sh
searchlens inspect --site sc-domain:example.com --url https://example.com/ --url https://example.com/about
```

Writes `inspect.json` in a new run directory, with each URL's index status as URL Inspection returned it.
`--out` works as for `export`. URL Inspection allows 2,000 calls a day per property; after a 429 that URL
and every later one is a `quota` gap, and the later ones are not requested.

## Development

```sh
go test ./...
go vet ./...
golangci-lint run
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
```

CI runs the same checks on every push and pull request.
