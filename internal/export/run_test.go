package export_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/bing"
	"github.com/vhco-pro/searchlens/internal/crux"
	"github.com/vhco-pro/searchlens/internal/export"
	"github.com/vhco-pro/searchlens/internal/google"
)

// hosts sends every request to srv, except hosts listed in fail, which get a transport error that
// quotes the full request URL the way Go's own errors do.
type hosts struct {
	srv  *httptest.Server
	fail map[string]bool
}

func (h hosts) RoundTrip(r *http.Request) (*http.Response, error) {
	if h.fail[r.URL.Host] {
		return nil, fmt.Errorf("dial tcp: connection refused for %s", r.URL.String())
	}
	u, _ := url.Parse(h.srv.URL)
	r2 := r.Clone(r.Context())
	r2.Header.Set("X-Host", r.URL.Host)
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, u.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func fakeClient(t *testing.T, h http.Handler, fail ...string) *export.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tr := hosts{srv: srv, fail: map[string]bool{}}
	for _, f := range fail {
		tr.fail[f] = true
	}
	c := export.NewClient(tr)
	c.Backoff = func(int) time.Duration { return 0 }
	return c
}

func writeToken(t *testing.T, access, refresh, secret string, expiry time.Time) google.Store {
	t.Helper()
	dir := t.TempDir()
	client := filepath.Join(dir, "client_secret.json")
	cj := fmt.Sprintf(`{"installed":{"client_id":"cid","client_secret":%q}}`, secret)
	if err := os.WriteFile(client, []byte(cj), 0o600); err != nil {
		t.Fatal(err)
	}
	store := google.Store{Dir: filepath.Join(dir, "searchlens")}
	tf := map[string]any{
		"client_file": client,
		"token":       map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expiry": expiry.Format(time.RFC3339)},
	}
	raw, _ := json.Marshal(tf)
	if err := os.MkdirAll(store.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.TokenPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return store
}

type config struct {
	client           *export.Client
	store            *google.Store
	bingKey, cruxKey string
}

// sources wires the three export sources the way the command does.
func sources(cfg config) []export.Source {
	site, from, to := "sc-domain:example.com", "2026-11-01", "2026-11-02"
	return []export.Source{
		{Name: "google", Fetch: func(ctx context.Context) (map[string]any, error) {
			if cfg.store == nil {
				return nil, export.ErrNotConfigured
			}
			ts, err := cfg.store.TokenSource(ctx, cfg.client)
			if err != nil {
				return nil, err
			}
			return (&google.API{Client: cfg.client, Tokens: ts}).Export(ctx, site, from, to)
		}},
		{Name: "bing", Fetch: func(ctx context.Context) (map[string]any, error) {
			if cfg.bingKey == "" {
				return nil, export.ErrNotConfigured
			}
			return (&bing.API{Client: cfg.client, Key: cfg.bingKey}).Export(ctx, bing.SiteURL(site, ""), from, to)
		}},
		{Name: "crux", Fetch: func(ctx context.Context) (map[string]any, error) {
			if cfg.cruxKey == "" {
				return nil, export.ErrNotConfigured
			}
			origin, _ := crux.Origin(site, "")
			return (&crux.API{Client: cfg.client, Key: cfg.cruxKey}).Export(ctx, origin)
		}},
	}
}

func newRun(out string, log io.Writer) export.Run {
	return export.Run{
		Out: out, Site: "sc-domain:example.com", From: "2026-11-01", To: "2026-11-02",
		Settings: map[string]any{"origin": "https://example.com"}, Log: log,
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

const cruxRecord = `{"record":{"metrics":{"cls":{"percentiles":{"p75":"0.01"}}},"collectionPeriod":{"firstDate":{"year":2026,"month":11,"day":9},"lastDate":{"year":2026,"month":12,"day":6}}}}`

func TestGaps(t *testing.T) {
	valid := time.Now().Add(time.Hour)
	cases := []struct {
		name    string
		google  func(w http.ResponseWriter, calls int)
		timeout bool
		reason  string
	}{
		{"google 403", func(w http.ResponseWriter, _ int) { w.WriteHeader(403) }, false, "http 403"},
		{"google 503 four times", func(w http.ResponseWriter, _ int) { w.WriteHeader(503) }, false, "http 503"},
		{"google times out", func(_ http.ResponseWriter, _ int) { time.Sleep(300 * time.Millisecond) }, true, "timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			googleCalls := 0
			c := fakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Host") == "chromeuxreport.googleapis.com" {
					_, _ = io.WriteString(w, cruxRecord)
					return
				}
				googleCalls++
				tc.google(w, googleCalls)
			}))
			if tc.timeout {
				c.HTTP.Timeout = 100 * time.Millisecond
			}
			store := writeToken(t, "AT", "RT", "CS", valid)
			var log bytes.Buffer
			dir, code, err := newRun(t.TempDir(), &log).Execute(context.Background(), sources(config{client: c, store: &store, cruxKey: "K"}))
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			g := readJSON(t, filepath.Join(dir, "google.json"))
			if g["status"] != "gap" || g["reason"] != tc.reason {
				t.Errorf("google.json status %v reason %v, want gap %s", g["status"], g["reason"], tc.reason)
			}
			if _, ok := g["totals"]; ok {
				t.Error("a gap file holds rows")
			}
			if tc.name == "google 503 four times" && googleCalls != 4 {
				t.Errorf("google requests = %d, want 4", googleCalls)
			}
			cr := readJSON(t, filepath.Join(dir, "crux.json"))
			if cr["status"] != "ok" || cr["views"] == nil {
				t.Errorf("crux.json = %v, want ok with views", cr)
			}
			if cr["from"] != "2026-11-01" || cr["to"] != "2026-11-02" {
				t.Errorf("crux.json range = %v..%v", cr["from"], cr["to"])
			}
			b := readJSON(t, filepath.Join(dir, "bing.json"))
			if b["status"] != "gap" || b["reason"] != "not configured" {
				t.Errorf("bing.json = %v", b)
			}
			for _, f := range []map[string]any{g, cr, b} {
				if f["schema_version"] != float64(1) || f["site"] != "sc-domain:example.com" || f["fetched_at"] == nil {
					t.Errorf("header missing: %v", f)
				}
			}
			run := readJSON(t, filepath.Join(dir, "run.json"))
			src := run["sources"].(map[string]any)
			if src["google"].(map[string]any)["reason"] != tc.reason || src["crux"].(map[string]any)["status"] != "ok" ||
				src["bing"].(map[string]any)["reason"] != "not configured" {
				t.Errorf("run.json sources = %v", src)
			}
		})
	}

	t.Run("no credentials at all", func(t *testing.T) {
		c := fakeClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("a request was sent without credentials")
		}))
		var log bytes.Buffer
		dir, code, err := newRun(t.TempDir(), &log).Execute(context.Background(), sources(config{client: c}))
		if err != nil || code != 0 {
			t.Fatalf("code %d, err %v; want 0", code, err)
		}
		for _, name := range []string{"google", "bing", "crux"} {
			f := readJSON(t, filepath.Join(dir, name+".json"))
			if f["status"] != "gap" || f["reason"] != "not configured" {
				t.Errorf("%s.json = %v", name, f)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "run.json")); err != nil {
			t.Errorf("run.json: %v", err)
		}
	})

	t.Run("read-only output directory", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "exports")
		if err := os.Mkdir(out, 0o500); err != nil {
			t.Fatal(err)
		}
		c := fakeClient(t, http.NotFoundHandler())
		var log bytes.Buffer
		_, code, err := newRun(out, &log).Execute(context.Background(), sources(config{client: c}))
		if err == nil || code != 1 {
			t.Fatalf("code %d, err %v; want 1 and an error", code, err)
		}
		var runs []string
		_ = filepath.WalkDir(out, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.Name() == "run.json" {
				runs = append(runs, p)
			}
			return nil
		})
		if len(runs) != 0 {
			t.Fatalf("run.json written: %v", runs)
		}
	})

	t.Run("two runs in the same second", func(t *testing.T) {
		out := t.TempDir()
		c := fakeClient(t, http.NotFoundHandler())
		fixed := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
		r := newRun(out, io.Discard)
		r.Now = func() time.Time { return fixed }
		if _, _, err := r.Execute(context.Background(), sources(config{client: c})); err != nil {
			t.Fatal(err)
		}
		if _, code, err := r.Execute(context.Background(), sources(config{client: c})); err == nil || code != 1 {
			t.Fatalf("second run: code %d, err %v; want a clash", code, err)
		}
	})
}

func TestNoSecrets(t *testing.T) {
	secrets := []string{"AT-SECRET-1", "RT-SECRET-2", "CS-SECRET-3", "BING-SECRET-4", "CRUX-SECRET-5"}
	echo := strings.Join(secrets, " ")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-Host") {
		case "oauth2.googleapis.com":
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"bad token `+echo+`"}`)
		default:
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"message":"denied for `+echo+`"}}`)
		}
	})

	out := t.TempDir()
	var log bytes.Buffer

	// Run one: a valid access token, Google and CrUX errors that echo every secret, and a Bing
	// transport error that carries its keyed URL.
	c := fakeClient(t, handler, "ssl.bing.com")
	store := writeToken(t, secrets[0], secrets[1], secrets[2], time.Now().Add(time.Hour))
	r := newRun(out, &log)
	r.Now = func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }
	if _, _, err := r.Execute(context.Background(), sources(config{client: c, store: &store, bingKey: secrets[3], cruxKey: secrets[4]})); err != nil {
		t.Fatal(err)
	}

	// Run two: an expired access token whose refresh Google refuses, echoing every secret.
	store2 := writeToken(t, secrets[0], secrets[1], secrets[2], time.Now().Add(-time.Hour))
	r.Now = func() time.Time { return time.Date(2026, 12, 9, 12, 0, 1, 0, time.UTC) }
	dir, _, err := r.Execute(context.Background(), sources(config{client: c, store: &store2}))
	if err != nil {
		t.Fatal(err)
	}
	if g := readJSON(t, filepath.Join(dir, "google.json")); g["reason"] != "sign-in expired" {
		t.Fatalf("google.json reason = %v, want sign-in expired", g["reason"])
	}
	if !strings.Contains(log.String(), "searchlens auth google") {
		t.Errorf("log does not tell the user to sign in again:\n%s", log.String())
	}

	files := 0
	err = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range secrets {
			if bytes.Contains(raw, []byte(s)) {
				t.Errorf("%s holds %s", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 8 {
		t.Errorf("searched %d files, want 8", files)
	}
	for _, s := range secrets {
		if strings.Contains(log.String(), s) {
			t.Errorf("log holds %s:\n%s", s, log.String())
		}
	}
}

func TestSlugDistinctProperties(t *testing.T) {
	a := "https://example.com/a/b/"
	b := "https://example.com/a-b/"

	slugA := export.Slug(a)
	slugB := export.Slug(b)
	if slugA == slugB {
		t.Fatalf("Slug(%q) == Slug(%q) == %q; want distinct slugs", a, b, slugA)
	}
	if slugA != export.Slug(a) {
		t.Fatalf("Slug(%q) is not stable: %q vs %q", a, slugA, export.Slug(a))
	}
	if !strings.HasPrefix(slugA, "https-example.com-a-b-") {
		t.Errorf("Slug(%q) = %q; want readable prefix", a, slugA)
	}

	out := t.TempDir()
	fixed := time.Date(2026, 12, 18, 7, 0, 0, 0, time.UTC)
	runFor := func(site string) string {
		r := export.Run{
			Out: out, Site: site, From: "2026-11-01", To: "2026-11-02",
			Log: io.Discard, Now: func() time.Time { return fixed },
		}
		dir, code, err := r.Execute(context.Background(), nil)
		if err != nil || code != 0 {
			t.Fatalf("Execute(%q): code %d, err %v", site, code, err)
		}
		return dir
	}

	dirA := runFor(a)
	dirB := runFor(b)
	if filepath.Dir(dirA) == filepath.Dir(dirB) {
		t.Fatalf("both properties wrote under the same parent directory: %s", filepath.Dir(dirA))
	}
}
