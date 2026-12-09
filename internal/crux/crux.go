// Package crux reads Chrome UX Report origin metrics.
package crux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/vhco-pro/searchlens/internal/export"
)

const endpoint = "https://chromeuxreport.googleapis.com/v1/records:queryRecord"

// Doer sends one request and returns a 2xx response or an error without the request URL.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// API reads CrUX with an API key, which travels in the request URL.
type API struct {
	Client Doer
	Key    string
}

// Origin is the scheme and host CrUX is asked about: override when set, otherwise derived from the
// Search Console property. An override with a path, query or fragment is refused.
func Origin(site, override string) (string, error) {
	if override == "" {
		if domain, ok := strings.CutPrefix(site, "sc-domain:"); ok {
			return "https://" + domain, nil
		}
		u, err := url.Parse(site)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "", fmt.Errorf("cannot derive an origin from %q; pass --origin", site)
		}
		return u.Scheme + "://" + u.Host, nil
	}
	u, err := url.Parse(override)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("--origin %q is not an origin such as https://example.com", override)
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(override, "#") {
		return "", fmt.Errorf("--origin %q has a path, query or fragment; give only the scheme and host", override)
	}
	return u.Scheme + "://" + u.Host, nil
}

type view struct {
	Status           string          `json:"status"`
	Metrics          json.RawMessage `json:"metrics,omitempty"`
	CollectionPeriod json.RawMessage `json:"collectionPeriod,omitempty"`
}

// Export queries the origin for all devices, PHONE and DESKTOP. A view CrUX answers with 404 is
// no_data; when all three are, the error is export.ErrNoCrUXData. Any other failure fails the source.
func (a *API) Export(ctx context.Context, origin string) (map[string]any, error) {
	views := map[string]view{}
	data := false
	for _, ff := range []string{"ALL", "PHONE", "DESKTOP"} {
		body := map[string]string{"origin": origin}
		if ff != "ALL" {
			body["formFactor"] = ff
		}
		raw, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?"+url.Values{"key": {a.Key}}.Encode(), bytes.NewReader(raw))
		if err != nil {
			return nil, errors.New("building the CrUX request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.Client.Do(req)
		var se *export.StatusError
		if errors.As(err, &se) && se.Code == http.StatusNotFound {
			views[ff] = view{Status: "no_data"}
			continue
		}
		if err != nil {
			return nil, err
		}
		var reply struct {
			Record struct {
				Metrics          json.RawMessage `json:"metrics"`
				CollectionPeriod json.RawMessage `json:"collectionPeriod"`
			} `json:"record"`
		}
		err = json.NewDecoder(resp.Body).Decode(&reply)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("reading the CrUX response: %w", err)
		}
		views[ff] = view{Status: "ok", Metrics: reply.Record.Metrics, CollectionPeriod: reply.Record.CollectionPeriod}
		data = true
	}
	fields := map[string]any{
		"origin": origin,
		"views":  views,
		"note":   "Each view covers CrUX's own last 28 days, given by its collectionPeriod, not the requested range.",
	}
	if !data {
		return fields, export.ErrNoCrUXData
	}
	return fields, nil
}
