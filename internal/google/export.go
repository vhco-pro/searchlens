package google

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	webmastersBase = "https://www.googleapis.com/webmasters/v3/sites/"
	pageSize       = 25000
	dayRowCap      = 50000
	day            = "2006-01-02"
)

// Doer sends one request and returns a 2xx response or an error without the request URL.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// API reads Search Console with a signed-in token.
type API struct {
	Client Doer
	Tokens oauth2.TokenSource
}

func (a *API) call(ctx context.Context, method, endpoint string, body, out any) error {
	tok, err := a.Tokens.Token()
	if err != nil {
		return err
	}
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding the request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	var req *http.Request
	if reader != nil {
		req, err = http.NewRequestWithContext(ctx, method, endpoint, reader)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, endpoint, http.NoBody)
	}
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	tok.SetAuthHeader(req)
	resp, err := a.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("reading the response: %w", err)
	}
	return nil
}

type query struct {
	StartDate  string   `json:"startDate"`
	EndDate    string   `json:"endDate"`
	Dimensions []string `json:"dimensions"`
	Type       string   `json:"type"`
	DataState  string   `json:"dataState"`
	RowLimit   int      `json:"rowLimit"`
	StartRow   int      `json:"startRow,omitempty"`
}

type queryReply struct {
	Rows     []json.RawMessage `json:"rows"`
	Metadata *struct {
		FirstIncompleteDate string `json:"first_incomplete_date"`
	} `json:"metadata"`
}

type capped struct {
	Date       string `json:"date"`
	Dimensions string `json:"dimensions"`
}

func (a *API) query(ctx context.Context, site string, q query) (queryReply, error) {
	q.Type, q.DataState, q.RowLimit = "web", "all", pageSize
	var r queryReply
	err := a.call(ctx, http.MethodPost, webmastersBase+url.QueryEscape(site)+"/searchAnalytics/query", q, &r)
	return r, err
}

// Export reads the totals, the per-day page and query rows and the sitemaps for [from, to].
func (a *API) Export(ctx context.Context, site, from, to string) (map[string]any, error) {
	start, err := time.Parse(day, from)
	if err != nil {
		return nil, fmt.Errorf("parsing --from: %w", err)
	}
	end, err := time.Parse(day, to)
	if err != nil {
		return nil, fmt.Errorf("parsing --to: %w", err)
	}

	totals, err := a.query(ctx, site, query{StartDate: from, EndDate: to, Dimensions: []string{"date"}})
	if err != nil {
		return nil, err
	}
	settled, err := settledThrough(totals)
	if err != nil {
		return nil, err
	}

	groupings := [][]string{{"date", "page"}, {"date", "page", "query"}}
	details := map[string][]json.RawMessage{}
	rowCap := []capped{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		date := d.Format(day)
		for _, dims := range groupings {
			name := strings.Join(dims, ",")
			n := 0
			for {
				page, err := a.query(ctx, site, query{StartDate: date, EndDate: date, Dimensions: dims, StartRow: n})
				if err != nil {
					return nil, err
				}
				if len(page.Rows) == 0 {
					break
				}
				details[name] = append(details[name], page.Rows...)
				n += len(page.Rows)
			}
			if n >= dayRowCap {
				rowCap = append(rowCap, capped{Date: date, Dimensions: name})
			}
		}
	}
	for _, dims := range []string{"date,page", "date,page,query"} {
		if details[dims] == nil {
			details[dims] = []json.RawMessage{}
		}
	}

	var maps struct {
		Sitemap []json.RawMessage `json:"sitemap"`
	}
	if err := a.call(ctx, http.MethodGet, webmastersBase+url.QueryEscape(site)+"/sitemaps", nil, &maps); err != nil {
		return nil, err
	}
	if maps.Sitemap == nil {
		maps.Sitemap = []json.RawMessage{}
	}
	if totals.Rows == nil {
		totals.Rows = []json.RawMessage{}
	}

	return map[string]any{
		"timezone":        "America/Los_Angeles",
		"totals":          totals.Rows,
		"settled_through": settled,
		"details":         details,
		"row_cap_reached": rowCap,
		"sitemaps":        maps.Sitemap,
		"note": "Page and query rows omit anonymized queries and rows past Google's daily limit, " +
			"so their sums can be lower than the totals.",
	}, nil
}

// settledThrough is the last day Google calls final: the day before first_incomplete_date when Google
// gives one, else the latest totals date, else nil. The requested range never sets it.
func settledThrough(r queryReply) (any, error) {
	if r.Metadata != nil && r.Metadata.FirstIncompleteDate != "" {
		d, err := time.Parse(day, r.Metadata.FirstIncompleteDate)
		if err != nil {
			return nil, fmt.Errorf("reading first_incomplete_date: %w", err)
		}
		return d.AddDate(0, 0, -1).Format(day), nil
	}
	latest := ""
	for _, raw := range r.Rows {
		var row struct {
			Keys []string `json:"keys"`
		}
		if err := json.Unmarshal(raw, &row); err != nil || len(row.Keys) == 0 {
			return nil, errors.New("reading a totals row")
		}
		if row.Keys[0] > latest {
			latest = row.Keys[0]
		}
	}
	if latest == "" {
		return nil, nil
	}
	return latest, nil
}
