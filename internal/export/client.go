// Package export holds what every source shares: the HTTP client, the fixed gap reasons and the run
// directory with its files.
package export

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

var (
	// ErrSignInExpired means Google refused the stored refresh token.
	ErrSignInExpired = errors.New("sign-in expired")
	// ErrNotConfigured means a source has no credentials.
	ErrNotConfigured = errors.New("not configured")
	// ErrNoCrUXData means CrUX has no data for any view of the origin.
	ErrNoCrUXData = errors.New("no CrUX data")
)

// StatusError is a response outside 2xx. It keeps only the status code, never the body.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("http %d", e.Code) }

// requestError replaces a transport error, whose text holds the request URL and so any key in it.
type requestError struct{ timeout bool }

func (e *requestError) Error() string {
	if e.timeout {
		return "request timed out"
	}
	return "request failed"
}

// Reason maps an error to one of the fixed gap reasons. It is the only place errors are classified.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	for _, known := range []error{ErrSignInExpired, ErrNotConfigured, ErrNoCrUXData} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	var se *StatusError
	if errors.As(err, &se) {
		if se.Code == http.StatusTooManyRequests {
			return "quota"
		}
		return fmt.Sprintf("http %d", se.Code)
	}
	var re *requestError
	if errors.As(err, &re) {
		if re.timeout {
			return "timeout"
		}
		return "network"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "network"
}

// Client sends requests without following redirects, retries a 429 or 5xx up to Retries times and
// returns errors that never contain the request URL or the response body.
type Client struct {
	HTTP    *http.Client
	Retries int
	Backoff func(attempt int) time.Duration
}

// NewClient returns a client over rt (nil for the default transport) with a 30-second timeout and
// three retries.
func NewClient(rt http.RoundTripper) *Client {
	return &Client{
		HTTP: &http.Client{
			Transport: rt,
			Timeout:   30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Retries: 3,
		Backoff: func(attempt int) time.Duration { return time.Second << attempt },
	}
}

// Do sends req and returns a 2xx response, or an error. The caller closes the response body.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		if attempt > 0 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, &requestError{}
			}
			req.Body = body
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			var ne net.Error
			return nil, &requestError{timeout: errors.As(err, &ne) && ne.Timeout()}
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		code := resp.StatusCode
		retryable := code == http.StatusTooManyRequests || code >= 500
		if !retryable || attempt >= c.Retries {
			return nil, &StatusError{Code: code}
		}
		select {
		case <-req.Context().Done():
			return nil, &requestError{timeout: true}
		case <-time.After(c.Backoff(attempt)):
		}
	}
}
