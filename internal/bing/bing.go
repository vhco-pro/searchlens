// Package bing reads Bing Webmaster query and page statistics.
package bing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	base = "https://ssl.bing.com/webmaster/api.svc/json/"
	day  = "2006-01-02"
)

// Doer sends one request and returns a 2xx response or an error without the request URL.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// API reads Bing Webmaster with an API key, which travels in the request URL.
type API struct {
	Client Doer
	Key    string
}

// SiteURL is override when set; otherwise https://<domain>/ for a domain property and the property
// URL for a URL-prefix property.
func SiteURL(site, override string) string {
	if override != "" {
		return override
	}
	if domain, ok := strings.CutPrefix(site, "sc-domain:"); ok {
		return "https://" + domain + "/"
	}
	return site
}

var bingDate = regexp.MustCompile(`^/Date\((-?\d+)([+-]\d{4})?\)/$`)

// rowDate reads Bing's /Date(ms±hhmm)/ as a calendar day in the offset Bing gives.
func rowDate(s string) (string, error) {
	m := bingDate.FindStringSubmatch(s)
	if m == nil {
		return "", fmt.Errorf("unexpected Bing date %q", s)
	}
	ms, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return "", fmt.Errorf("unexpected Bing date %q", s)
	}
	loc := time.UTC
	if m[2] != "" {
		h, _ := strconv.Atoi(m[2][1:3])
		mi, _ := strconv.Atoi(m[2][3:])
		off := h*3600 + mi*60
		if m[2][0] == '-' {
			off = -off
		}
		loc = time.FixedZone("", off)
	}
	return time.UnixMilli(ms).In(loc).Format(day), nil
}

func (a *API) stats(ctx context.Context, method, siteURL, from, to string, latest *string) ([]json.RawMessage, error) {
	q := url.Values{"siteUrl": {siteURL}, "apikey": {a.Key}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+method+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return nil, errors.New("building the Bing request")
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var reply struct {
		D []json.RawMessage `json:"d"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return nil, fmt.Errorf("reading the Bing response: %w", err)
	}
	kept := []json.RawMessage{}
	for _, raw := range reply.D {
		var row struct {
			Date string `json:"Date"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("reading a Bing row: %w", err)
		}
		d, err := rowDate(row.Date)
		if err != nil {
			return nil, err
		}
		if d < from || d > to {
			continue
		}
		kept = append(kept, raw)
		if d > *latest {
			*latest = d
		}
	}
	return kept, nil
}

// Export reads the query and page statistics and keeps the rows dated inside [from, to]. Bing updates
// weekly and gives no finality signal, so finality is unknown.
func (a *API) Export(ctx context.Context, siteURL, from, to string) (map[string]any, error) {
	latest := ""
	queries, err := a.stats(ctx, "GetQueryStats", siteURL, from, to, &latest)
	if err != nil {
		return nil, err
	}
	pages, err := a.stats(ctx, "GetPageStats", siteURL, from, to, &latest)
	if err != nil {
		return nil, err
	}
	var latestDate any
	if latest != "" {
		latestDate = latest
	}
	return map[string]any{
		"site_url":    siteURL,
		"query_stats": queries,
		"page_stats":  pages,
		"finality":    "unknown",
		"latest_date": latestDate,
	}, nil
}
