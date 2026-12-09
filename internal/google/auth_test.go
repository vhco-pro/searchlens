package google

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/export"
)

const clientJSON = `{"installed":{"client_id":"cid.apps.googleusercontent.com","client_secret":"CLIENT-SECRET-X",
"auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token",
"redirect_uris":["http://localhost"]}}`

func writeClient(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "client_secret.json")
	if err := os.WriteFile(p, []byte(clientJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// tokenEndpoint answers the code exchange after checking the PKCE verifier against the challenge
// the browser saw, and answers refreshes with refreshReply.
type tokenEndpoint struct {
	challenge    string
	refreshCode  int
	refreshReply string
	refreshes    int
	failFirst    int  // answer this many refreshes with 503 first
	stall        bool // answer a refresh with a 200 and part of the body, then hang
}

func (e *tokenEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/token" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	w.Header().Set("Content-Type", "application/json")
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != e.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"AT-1","refresh_token":"RT-1","expires_in":3600,"token_type":"Bearer"}`)
	case "refresh_token":
		e.refreshes++
		if e.stall {
			_, _ = io.WriteString(w, `{"access_token":`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if e.refreshes <= e.failFirst {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Form.Get("refresh_token") != "RT-1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(e.refreshCode)
		_, _ = io.WriteString(w, e.refreshReply)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// browser plays the user: it checks the consent URL and calls the loopback redirect.
func browser(t *testing.T, ep *tokenEndpoint, tamperState bool) func(string) error {
	return func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		if u.Host != "accounts.google.com" {
			t.Errorf("consent host = %q", u.Host)
		}
		if got := q.Get("scope"); got != "https://www.googleapis.com/auth/webmasters.readonly" {
			t.Errorf("scope = %q, want only webmasters.readonly", got)
		}
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			t.Errorf("missing PKCE challenge: %v", q)
		}
		if q.Get("state") == "" {
			t.Error("missing state")
		}
		redirect := q.Get("redirect_uri")
		if !strings.HasPrefix(redirect, "http://127.0.0.1:") {
			t.Errorf("redirect_uri = %q", redirect)
		}
		ep.challenge = q.Get("code_challenge")
		state := q.Get("state")
		if tamperState {
			state = "forged"
		}
		go func() {
			resp, err := http.Get(redirect + "?code=the-code&state=" + url.QueryEscape(state))
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

func TestAuth(t *testing.T) {
	t.Run("sign in saves the token privately", func(t *testing.T) {
		ep := &tokenEndpoint{}
		fake := newFakeGoogle(t, ep)
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		clientFile := writeClient(t)
		l := Login{ClientFile: clientFile, Store: store, HTTP: fake.client().HTTP, Open: browser(t, ep, false), Out: io.Discard}
		if err := l.Run(context.Background()); err != nil {
			t.Fatalf("login: %v", err)
		}
		if m := mode(t, store.Dir); m != 0o700 {
			t.Errorf("dir mode = %o, want 700", m)
		}
		if m := mode(t, store.TokenPath()); m != 0o600 {
			t.Errorf("token mode = %o, want 600", m)
		}
		raw, _ := os.ReadFile(store.TokenPath())
		if !strings.Contains(string(raw), "RT-1") || !strings.Contains(string(raw), clientFile) {
			t.Errorf("token file lacks the refresh token or client path: %s", raw)
		}
		if strings.Contains(string(raw), "CLIENT-SECRET-X") {
			t.Error("token file holds the client secret")
		}
	})

	t.Run("an existing open directory is tightened", func(t *testing.T) {
		ep := &tokenEndpoint{}
		fake := newFakeGoogle(t, ep)
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		if err := os.Mkdir(store.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		l := Login{ClientFile: writeClient(t), Store: store, HTTP: fake.client().HTTP, Open: browser(t, ep, false), Out: io.Discard}
		if err := l.Run(context.Background()); err != nil {
			t.Fatalf("login: %v", err)
		}
		if m := mode(t, store.Dir); m != 0o700 {
			t.Errorf("dir mode = %o, want 700", m)
		}
	})

	t.Run("a mismatched state is refused", func(t *testing.T) {
		ep := &tokenEndpoint{}
		fake := newFakeGoogle(t, ep)
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		l := Login{ClientFile: writeClient(t), Store: store, HTTP: fake.client().HTTP, Open: browser(t, ep, true), Out: io.Discard}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := l.Run(ctx); err == nil {
			t.Fatal("login with a forged state succeeded")
		}
		if _, err := os.Stat(store.TokenPath()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("token file exists after a refused sign-in: %v", err)
		}
		for _, r := range fake.requests() {
			if strings.Contains(r, "/token") {
				t.Fatalf("code was exchanged despite the forged state: %s", r)
			}
		}
	})

	expired := func(t *testing.T, clientFile string) Store {
		t.Helper()
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		f := tokenFile{ClientFile: clientFile}
		f.Token.AccessToken = "AT-OLD"
		f.Token.RefreshToken = "RT-1"
		f.Token.TokenType = "Bearer"
		f.Token.Expiry = time.Now().Add(-time.Hour)
		if err := store.save(f); err != nil {
			t.Fatal(err)
		}
		return store
	}

	t.Run("a later run refreshes an expired token", func(t *testing.T) {
		ep := &tokenEndpoint{refreshCode: 200, refreshReply: `{"access_token":"AT-2","expires_in":3600,"token_type":"Bearer"}`}
		fake := newFakeGoogle(t, ep)
		store := expired(t, writeClient(t))
		ts, err := store.TokenSource(context.Background(), fake.client())
		if err != nil {
			t.Fatal(err)
		}
		tok, err := ts.Token()
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if tok.AccessToken != "AT-2" || ep.refreshes != 1 {
			t.Fatalf("access token %q after %d refreshes", tok.AccessToken, ep.refreshes)
		}
		var saved tokenFile
		raw, _ := os.ReadFile(store.TokenPath())
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		if saved.Token.AccessToken != "AT-2" || saved.Token.RefreshToken != "RT-1" {
			t.Fatalf("saved token = %+v", saved.Token)
		}
		if m := mode(t, store.TokenPath()); m != 0o600 {
			t.Errorf("token mode after refresh = %o", m)
		}
	})

	t.Run("a refresh answered 503 is retried", func(t *testing.T) {
		ep := &tokenEndpoint{failFirst: 1, refreshCode: 200, refreshReply: `{"access_token":"AT-2","expires_in":3600,"token_type":"Bearer"}`}
		fake := newFakeGoogle(t, ep)
		store := expired(t, writeClient(t))
		ts, err := store.TokenSource(context.Background(), fake.client())
		if err != nil {
			t.Fatal(err)
		}
		tok, err := ts.Token()
		if err != nil || tok.AccessToken != "AT-2" || ep.refreshes != 2 {
			t.Fatalf("token %v, err %v after %d refreshes; want AT-2 after 2", tok, err, ep.refreshes)
		}
	})

	t.Run("a refresh that stalls mid-body is a timeout", func(t *testing.T) {
		ep := &tokenEndpoint{stall: true}
		fake := newFakeGoogle(t, ep)
		store := expired(t, writeClient(t))
		c := fake.client()
		c.HTTP.Timeout = 50 * time.Millisecond
		c.Retries = 0
		ts, err := store.TokenSource(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ts.Token()
		if got := export.Reason(err); got != "timeout" {
			t.Fatalf("reason = %q, want timeout", got)
		}
	})

	t.Run("invalid_grant means sign-in expired", func(t *testing.T) {
		ep := &tokenEndpoint{refreshCode: 400, refreshReply: `{"error":"invalid_grant","error_description":"Token has been expired or revoked. RT-1"}`}
		fake := newFakeGoogle(t, ep)
		store := expired(t, writeClient(t))
		ts, err := store.TokenSource(context.Background(), fake.client())
		if err != nil {
			t.Fatal(err)
		}
		_, err = ts.Token()
		if got := export.Reason(err); got != "sign-in expired" {
			t.Fatalf("reason = %q, want sign-in expired", got)
		}
		if strings.Contains(err.Error(), "RT-1") {
			t.Fatalf("error text holds the refresh token: %v", err)
		}
	})

	t.Run("a relative client path still refreshes from another directory", func(t *testing.T) {
		ep := &tokenEndpoint{refreshCode: 200, refreshReply: `{"access_token":"AT-2","expires_in":3600,"token_type":"Bearer"}`}
		fake := newFakeGoogle(t, ep)
		t.Chdir(filepath.Dir(writeClient(t)))
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		l := Login{ClientFile: "client_secret.json", Store: store, HTTP: fake.client().HTTP, Open: browser(t, ep, false), Out: io.Discard}
		if err := l.Run(context.Background()); err != nil {
			t.Fatalf("login: %v", err)
		}
		var f tokenFile
		raw, _ := os.ReadFile(store.TokenPath())
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		f.Token.Expiry = time.Now().Add(-time.Hour)
		if err := store.save(f); err != nil {
			t.Fatal(err)
		}
		t.Chdir(t.TempDir())
		ts, err := store.TokenSource(context.Background(), fake.client())
		if err != nil {
			t.Fatalf("token source from another directory: %v", err)
		}
		if tok, err := ts.Token(); err != nil || tok.AccessToken != "AT-2" {
			t.Fatalf("refresh from another directory: %v", err)
		}
	})

	t.Run("a refused consent keeps the redirect's text out of the error", func(t *testing.T) {
		fake := newFakeGoogle(t, &tokenEndpoint{})
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		open := func(raw string) error {
			u, err := url.Parse(raw)
			if err != nil {
				return err
			}
			q := u.Query()
			go func() {
				resp, err := http.Get(q.Get("redirect_uri") + "?error=CLIENT-SECRET-X&state=" + url.QueryEscape(q.Get("state")))
				if err == nil {
					resp.Body.Close()
				}
			}()
			return nil
		}
		l := Login{ClientFile: writeClient(t), Store: store, HTTP: fake.client().HTTP, Open: open, Out: io.Discard}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := l.Run(ctx)
		if err == nil {
			t.Fatal("a refused consent signed in")
		}
		if strings.Contains(err.Error(), "CLIENT-SECRET-X") {
			t.Fatalf("error holds the redirect's text: %v", err)
		}
	})

	t.Run("a refused code exchange does not tell the browser it is signed in", func(t *testing.T) {
		fake := newFakeGoogle(t, &tokenEndpoint{})
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		page := make(chan string, 1)
		open := func(raw string) error {
			u, err := url.Parse(raw)
			if err != nil {
				return err
			}
			q := u.Query()
			go func() {
				resp, err := http.Get(q.Get("redirect_uri") + "?code=wrong-code&state=" + url.QueryEscape(q.Get("state")))
				if err != nil {
					page <- err.Error()
					return
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				page <- string(b)
			}()
			return nil
		}
		l := Login{ClientFile: writeClient(t), Store: store, HTTP: fake.client().HTTP, Open: open, Out: io.Discard}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := l.Run(ctx); err == nil {
			t.Fatal("a refused code exchange signed in")
		}
		if got := <-page; strings.Contains(got, "signed in") || !strings.Contains(got, "terminal") {
			t.Errorf("browser page = %q, want it to send the user to the terminal", got)
		}
	})

	t.Run("a malformed token file is not configured", func(t *testing.T) {
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		if err := os.MkdirAll(store.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.TokenPath(), []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := store.TokenSource(context.Background(), export.NewClient(nil))
		if !errors.Is(err, ErrNotConfigured) || export.IsLocal(err) {
			t.Fatalf("err = %v, want ErrNotConfigured and not a local failure", err)
		}
	})

	t.Run("no token file is not configured", func(t *testing.T) {
		store := Store{Dir: filepath.Join(t.TempDir(), "searchlens")}
		_, err := store.TokenSource(context.Background(), export.NewClient(nil))
		if !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("err = %v, want ErrNotConfigured", err)
		}
	})
}
