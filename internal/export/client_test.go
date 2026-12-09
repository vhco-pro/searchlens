package export

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fastClient() *Client {
	c := NewClient(nil)
	c.Backoff = func(int) time.Duration { return 0 }
	return c
}

func TestClientRedirectNotFollowed(t *testing.T) {
	var followed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			followed.Add(1)
			return
		}
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/start", http.NoBody)
	_, err := fastClient().Do(req)
	if got := Reason(err); got != "http 302" {
		t.Fatalf("reason = %q, want http 302", got)
	}
	if followed.Load() != 0 {
		t.Fatal("redirect was followed")
	}
}

func TestClientRetries(t *testing.T) {
	cases := []struct {
		name     string
		codes    []int
		want     string
		requests int32
	}{
		{"503 four times", []int{503, 503, 503, 503}, "http 503", 4},
		{"429 four times", []int{429, 429, 429, 429}, "quota", 4},
		{"500 then ok", []int{500, 500, 200}, "", 3},
		{"404 not retried", []int{404}, "http 404", 1},
		{"403 not retried", []int{403}, "http 403", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := n.Add(1) - 1
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"q":1}` {
					t.Errorf("attempt %d body = %q", i, body)
				}
				code := 200
				if int(i) < len(tc.codes) {
					code = tc.codes[i]
				}
				w.WriteHeader(code)
			}))
			defer srv.Close()

			req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"q":1}`))
			resp, err := fastClient().Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if got := Reason(err); got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
			if n.Load() != tc.requests {
				t.Fatalf("requests = %d, want %d", n.Load(), tc.requests)
			}
		})
	}
}

func TestClientNoRetries(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := fastClient()
	c.Retries = 0
	req, _ := http.NewRequest(http.MethodGet, srv.URL, http.NoBody)
	_, err := c.Do(req)
	if Reason(err) != "quota" || n.Load() != 1 {
		t.Fatalf("reason %q after %d requests, want quota after 1", Reason(err), n.Load())
	}
}

func TestClientErrorsHideURL(t *testing.T) {
	const key = "SECRETKEY123"

	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	c := fastClient()
	c.HTTP.Timeout = 50 * time.Millisecond
	c.Retries = 0
	req, _ := http.NewRequest(http.MethodGet, slow.URL+"/x?apikey="+key, http.NoBody)
	_, err := c.Do(req)
	if Reason(err) != "timeout" {
		t.Fatalf("slow server: reason %q, want timeout", Reason(err))
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("timeout error contains the key: %v", err)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	addr := closed.URL
	closed.Close()
	req, _ = http.NewRequest(http.MethodGet, addr+"/x?apikey="+key, http.NoBody)
	_, err = fastClient().Do(req)
	if Reason(err) != "network" {
		t.Fatalf("closed server: reason %q, want network", Reason(err))
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("network error contains the key: %v", err)
	}
}

func TestReasonBodyTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"rows":[`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := fastClient()
	c.HTTP.Timeout = 50 * time.Millisecond
	req, _ := http.NewRequest(http.MethodGet, srv.URL, http.NoBody)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("headers: %v", err)
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	if err == nil {
		t.Fatal("read finished, want a timeout")
	}
	if got := Reason(fmt.Errorf("reading the response: %w", err)); got != "timeout" {
		t.Fatalf("reason %q, want timeout", got)
	}
}

func TestReasonFixedSet(t *testing.T) {
	if got := Reason(ErrSignInExpired); got != "sign-in expired" {
		t.Fatalf("sign-in: %q", got)
	}
	if got := Reason(errors.New("Post \"https://x?key=abc\": boom")); got != "network" {
		t.Fatalf("unknown error: %q", got)
	}
}
