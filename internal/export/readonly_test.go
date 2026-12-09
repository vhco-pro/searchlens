package export_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/export"
	"github.com/vhco-pro/searchlens/internal/google"
)

// allowed is the Design endpoint list: METHOD scheme://host/path.
var allowed = map[string]bool{
	"POST https://oauth2.googleapis.com/token":                                                          true,
	"POST https://www.googleapis.com/webmasters/v3/sites/sc-domain%3Aexample.com/searchAnalytics/query": true,
	"GET https://www.googleapis.com/webmasters/v3/sites/sc-domain%3Aexample.com/sitemaps":               true,
	"POST https://searchconsole.googleapis.com/v1/urlInspection/index:inspect":                          true,
	"GET https://ssl.bing.com/webmaster/api.svc/json/GetQueryStats":                                     true,
	"GET https://ssl.bing.com/webmaster/api.svc/json/GetPageStats":                                      true,
	"POST https://chromeuxreport.googleapis.com/v1/records:queryRecord":                                 true,
}

// recorder notes every request searchlens sends and hands it to one fake server.
type recorder struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Method+" "+req.URL.Scheme+"://"+req.URL.Host+req.URL.EscapedPath())
	r.mu.Unlock()
	u, _ := url.Parse(r.srv.URL)
	r2 := req.Clone(req.Context())
	r2.Header.Set("X-Host", req.URL.Host)
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, u.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func (r *recorder) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}

func newRecorder(t *testing.T, h http.HandlerFunc) (*recorder, *export.Client) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	rec := &recorder{srv: srv}
	c := export.NewClient(rec)
	c.Backoff = func(int) time.Duration { return 0 }
	return rec, c
}

// fakeAPIs answers every allowed endpoint. The token endpoint returns an access token that is already
// inside oauth2's expiry margin, so the first data request refreshes it.
func fakeAPIs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Header.Get("X-Host") == "oauth2.googleapis.com":
		_, _ = io.WriteString(w, `{"access_token":"AT","refresh_token":"RT","token_type":"Bearer","expires_in":1}`)
	case strings.HasSuffix(r.URL.Path, "/searchAnalytics/query"):
		_, _ = io.WriteString(w, `{"rows":[]}`)
	case strings.HasSuffix(r.URL.Path, "/sitemaps"):
		_, _ = io.WriteString(w, `{"sitemap":[]}`)
	case strings.HasSuffix(r.URL.Path, "index:inspect"):
		_, _ = io.WriteString(w, `{"inspectionResult":{"indexStatusResult":{"verdict":"PASS"}}}`)
	case r.Header.Get("X-Host") == "ssl.bing.com":
		_, _ = io.WriteString(w, `{"d":[]}`)
	default:
		w.WriteHeader(404)
	}
}

// browser plays the user's browser: it follows the consent link straight back to the loopback
// redirect with a code and the state searchlens sent.
func browser(t *testing.T) func(string) error {
	return func(page string) error {
		u, err := url.Parse(page)
		if err != nil {
			return err
		}
		if u.Host != "accounts.google.com" {
			t.Errorf("consent page host = %s", u.Host)
		}
		q := u.Query()
		back := q.Get("redirect_uri") + "?state=" + url.QueryEscape(q.Get("state")) + "&code=C"
		go func() {
			resp, err := http.Get(back)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}
}

func TestReadOnly(t *testing.T) {
	t.Run("sign-in, refresh, export and inspect", func(t *testing.T) {
		rec, c := newRecorder(t, fakeAPIs)
		dir := t.TempDir()
		clientFile := filepath.Join(dir, "client_secret.json")
		if err := os.WriteFile(clientFile, []byte(`{"installed":{"client_id":"cid","client_secret":"cs"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		store := google.Store{Dir: filepath.Join(dir, "searchlens")}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		l := google.Login{ClientFile: clientFile, Store: store, HTTP: c.HTTP, Open: browser(t), Out: io.Discard}
		if err := l.Run(ctx); err != nil {
			t.Fatalf("sign-in: %v", err)
		}
		afterSignIn := len(rec.requests())

		cfg := config{client: c, store: &store, bingKey: "BK", cruxKey: "CK"}
		if _, code, err := newRun(t.TempDir(), io.Discard).Execute(ctx, sources(cfg)); err != nil || code != 0 {
			t.Fatalf("export: code %d, err %v", code, err)
		}

		ic := export.NewClient(rec)
		ic.Retries = 0
		ts, err := store.TokenSource(ctx, ic)
		if err != nil {
			t.Fatal(err)
		}
		fields, err := (&google.API{Client: ic, Tokens: ts}).Inspect(ctx, "sc-domain:example.com", []string{"https://example.com/"})
		if err != nil || fields == nil {
			t.Fatalf("inspect: %v", err)
		}

		seen := rec.requests()
		hit := map[string]int{}
		for _, s := range seen {
			if !allowed[s] {
				t.Errorf("request outside the endpoint list: %s", s)
			}
			hit[s]++
		}
		for e := range allowed {
			if hit[e] == 0 {
				t.Errorf("endpoint never exercised: %s", e)
			}
		}
		if afterSignIn != 1 {
			t.Errorf("sign-in sent %d requests, want 1 code exchange", afterSignIn)
		}
		if n := hit["POST https://oauth2.googleapis.com/token"]; n < 2 {
			t.Errorf("token endpoint hit %d times, want the exchange and at least one refresh", n)
		}
	})

	t.Run("a redirect is not followed", func(t *testing.T) {
		rec, c := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
			http.Redirect(w, &http.Request{}, "https://elsewhere.example/steal", http.StatusFound)
		})
		dir, _, err := newRun(t.TempDir(), io.Discard).Execute(context.Background(), sources(config{client: c, cruxKey: "CK"}))
		if err != nil {
			t.Fatal(err)
		}
		if f := readJSON(t, filepath.Join(dir, "crux.json")); f["reason"] != "http 302" {
			t.Errorf("crux.json reason = %v, want http 302", f["reason"])
		}
		for _, s := range rec.requests() {
			if !allowed[s] {
				t.Errorf("request outside the endpoint list: %s", s)
			}
		}
		if n := len(rec.requests()); n != 3 {
			t.Errorf("%d requests, want 3, one per CrUX view (a redirect was followed or a call retried)", n)
		}
	})
}
