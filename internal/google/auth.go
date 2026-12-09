// Package google reads Search Console data with a read-only OAuth sign-in.
package google

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/vhco-pro/searchlens/internal/export"
)

const (
	// Scope is the only scope searchlens asks for.
	Scope    = "https://www.googleapis.com/auth/webmasters.readonly"
	authURL  = "https://accounts.google.com/o/oauth2/auth"
	tokenURL = "https://oauth2.googleapis.com/token"
)

// ErrNotConfigured means there is no usable sign-in.
var ErrNotConfigured = export.ErrNotConfigured

// Store is the directory holding the Google token.
type Store struct{ Dir string }

// DefaultStore is <user config dir>/searchlens.
func DefaultStore() (Store, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return Store{}, fmt.Errorf("finding the user config directory: %w", err)
	}
	return Store{Dir: filepath.Join(d, "searchlens")}, nil
}

// TokenPath is the token file's path.
func (s Store) TokenPath() string { return filepath.Join(s.Dir, "google-token.json") }

type tokenFile struct {
	ClientFile string       `json:"client_file"`
	Token      oauth2.Token `json:"token"`
}

func (s Store) save(f tokenFile) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", s.Dir, err)
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return fmt.Errorf("restricting %s: %w", s.Dir, err)
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the token: %w", err)
	}
	return export.WriteFile(s.TokenPath(), data, 0o600)
}

func readClient(path string) (*oauth2.Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the OAuth client file: %w", err)
	}
	var f struct {
		Installed *struct {
			ClientID     string `json:"client_id"`
			ClientSecret string `json:"client_secret"`
		} `json:"installed"`
	}
	if err := json.Unmarshal(raw, &f); err != nil || f.Installed == nil || f.Installed.ClientID == "" {
		return nil, fmt.Errorf("%s is not an OAuth desktop client file", path)
	}
	return &oauth2.Config{
		ClientID:     f.Installed.ClientID,
		ClientSecret: f.Installed.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: authURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       []string{Scope},
	}, nil
}

// transient reports whether the token endpoint answered with a 429 or 5xx.
func transient(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) || re.Response == nil {
		return false
	}
	return re.Response.StatusCode == http.StatusTooManyRequests || re.Response.StatusCode >= 500
}

// tokenErr turns a token endpoint error into one that carries no response body.
func tokenErr(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		if re.ErrorCode == "invalid_grant" {
			return export.ErrSignInExpired
		}
		if re.Response != nil {
			return &export.StatusError{Code: re.Response.StatusCode}
		}
	}
	// oauth2 flattens a body read error with %v, so a timeout there survives only in the text the
	// standard library gives it.
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() || strings.Contains(err.Error(), "Client.Timeout") {
		return context.DeadlineExceeded
	}
	return errors.New("token request failed")
}

// Login signs the user in through the browser with a loopback redirect, PKCE and a random state.
type Login struct {
	ClientFile string
	Store      Store
	HTTP       *http.Client
	Open       func(url string) error
	Out        io.Writer
}

// Run completes one sign-in and saves the token.
func (l Login) Run(ctx context.Context) error {
	clientFile, err := filepath.Abs(l.ClientFile)
	if err != nil {
		return fmt.Errorf("finding the OAuth client file: %w", err)
	}
	cfg, err := readClient(clientFile)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for the sign-in redirect: %w", err)
	}
	cfg.RedirectURL = "http://" + ln.Addr().String() + "/"

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("creating the sign-in state: %w", err)
	}
	state := base64.RawURLEncoding.EncodeToString(buf)
	verifier := oauth2.GenerateVerifier()

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	finish := func(r result) {
		select {
		case done <- r:
		default:
		}
	}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("state") != state:
			http.Error(w, "The sign-in state does not match. Start again with searchlens auth google.", http.StatusBadRequest)
			finish(result{err: errors.New("the sign-in state did not match; start again")})
		case q.Get("error") != "":
			http.Error(w, "Google did not grant access.", http.StatusBadRequest)
			finish(result{err: errors.New("access was not granted; start again")})
		case q.Get("code") == "":
			http.Error(w, "No code in the redirect.", http.StatusBadRequest)
			finish(result{err: errors.New("the redirect held no code")})
		default:
			_, _ = io.WriteString(w, "searchlens received Google's answer. Return to the terminal to see whether sign-in finished.\n")
			finish(result{code: q.Get("code")})
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	page := cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "consent"))
	fmt.Fprintf(l.Out, "Sign in to Google on this page:\n\n%s\n\n", page)
	if l.Open != nil {
		if err := l.Open(page); err != nil {
			fmt.Fprintln(l.Out, "No browser opened; open the page above yourself.")
		}
	}

	var r result
	select {
	case <-ctx.Done():
		return errors.New("the sign-in timed out")
	case r = <-done:
	}
	if r.err != nil {
		return r.err
	}

	tok, err := cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, l.HTTP), r.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return fmt.Errorf("exchanging the sign-in code: %s", export.Reason(tokenErr(err)))
	}
	if tok.RefreshToken == "" {
		return errors.New("no refresh token was returned; sign in again")
	}
	return l.Store.save(tokenFile{ClientFile: clientFile, Token: *tok})
}

// TokenSource returns the saved sign-in, refreshing it when it expires and saving each new token.
// A refresh answered with a 429 or 5xx is retried with c's policy. Its errors carry no token endpoint
// text; a refused refresh token is export.ErrSignInExpired. A missing or unreadable token file, or
// client file, is ErrNotConfigured: signing in again fixes it.
func (s Store) TokenSource(ctx context.Context, c *export.Client) (oauth2.TokenSource, error) {
	raw, err := os.ReadFile(s.TokenPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, fmt.Errorf("%w: reading the Google token: %v", ErrNotConfigured, err)
	}
	var f tokenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%w: %s is not a searchlens token file", ErrNotConfigured, s.TokenPath())
	}
	cfg, err := readClient(f.ClientFile)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.HTTP)
	return &savingSource{ctx: ctx, client: c, store: s, file: f, base: cfg.TokenSource(ctx, &f.Token)}, nil
}

type savingSource struct {
	mu     sync.Mutex
	ctx    context.Context
	client *export.Client
	store  Store
	file   tokenFile
	base   oauth2.TokenSource
}

func (s *savingSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.base.Token()
	for attempt := 0; err != nil && attempt < s.client.Retries && transient(err); attempt++ {
		select {
		case <-s.ctx.Done():
			return nil, tokenErr(err)
		case <-time.After(s.client.Backoff(attempt)):
		}
		t, err = s.base.Token()
	}
	if err != nil {
		return nil, tokenErr(err)
	}
	if t.AccessToken != s.file.Token.AccessToken {
		s.file.Token = *t
		if err := s.store.save(s.file); err != nil {
			return nil, export.Local(err)
		}
	}
	return t, nil
}
