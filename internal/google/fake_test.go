package google

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/export"
)

// fakeGoogle serves every Google host from one httptest server and records each request searchlens
// sends, with the host it was addressed to.
type fakeGoogle struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []string
}

func newFakeGoogle(t *testing.T, h http.Handler) *fakeGoogle {
	t.Helper()
	f := &fakeGoogle{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.URL.Scheme+"://"+r.URL.Host+r.URL.EscapedPath())
	f.mu.Unlock()
	target, _ := url.Parse(f.srv.URL)
	r2 := r.Clone(r.Context())
	r2.Header.Set("X-Original-Host", r.URL.Host)
	r2.URL.Scheme = target.Scheme
	r2.URL.Host = target.Host
	r2.Host = target.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func (f *fakeGoogle) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *fakeGoogle) client() *export.Client {
	c := export.NewClient(f)
	c.Backoff = func(int) time.Duration { return 0 }
	return c
}
