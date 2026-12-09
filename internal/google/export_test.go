package google

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

// analyticsFake answers Search Analytics and sitemaps like Google. totals is the date-grouped reply
// body; detail gives the number of rows a day has for a grouping.
type analyticsFake struct {
	t        *testing.T
	totals   string
	detail   func(day, dims string) int
	requests map[string]int
}

type analyticsBody struct {
	StartDate  string   `json:"startDate"`
	EndDate    string   `json:"endDate"`
	Dimensions []string `json:"dimensions"`
	Type       string   `json:"type"`
	DataState  string   `json:"dataState"`
	RowLimit   int      `json:"rowLimit"`
	StartRow   int      `json:"startRow"`
}

const sitePath = "/webmasters/v3/sites/sc-domain%3Aexample.com/"

func (f *analyticsFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer AT-1" {
		f.t.Errorf("authorization = %q", r.Header.Get("Authorization"))
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.EscapedPath() == sitePath+"sitemaps":
		_, _ = io.WriteString(w, `{"sitemap":[{"path":"https://example.com/sitemap.xml","lastDownloaded":"2026-11-01T00:00:00Z","contents":[{"type":"web","submitted":"12"}]}]}`)
	case r.Method == http.MethodPost && r.URL.EscapedPath() == sitePath+"searchAnalytics/query":
		var b analyticsBody
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			f.t.Fatalf("decoding the query: %v", err)
		}
		if b.Type != "web" || b.DataState != "all" || b.RowLimit != 25000 {
			f.t.Errorf("query settings = %+v", b)
		}
		dims := strings.Join(b.Dimensions, ",")
		f.requests[dims]++
		if dims == "date" {
			_, _ = io.WriteString(w, f.totals)
			return
		}
		if b.StartDate != b.EndDate {
			f.t.Errorf("detail query spans %s to %s, want one day", b.StartDate, b.EndDate)
		}
		n := f.detail(b.StartDate, dims) - b.StartRow
		if n > 25000 {
			n = 25000
		}
		rows := make([]string, 0, max(n, 0))
		for i := 0; i < n; i++ {
			keys := fmt.Sprintf(`"%s","https://example.com/p%d"`, b.StartDate, b.StartRow+i)
			if dims == "date,page,query" {
				keys += `,"q"`
			}
			rows = append(rows, fmt.Sprintf(`{"keys":[%s],"clicks":1,"impressions":2,"ctr":0.5,"position":3}`, keys))
		}
		if len(rows) == 0 {
			_, _ = io.WriteString(w, `{"responseAggregationType":"byPage"}`)
			return
		}
		_, _ = io.WriteString(w, `{"rows":[`+strings.Join(rows, ",")+`],"responseAggregationType":"byPage"}`)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		http.NotFound(w, r)
	}
}

func totalsRows(days ...string) string {
	rows := make([]string, len(days))
	for i, d := range days {
		rows[i] = fmt.Sprintf(`{"keys":["%s"],"clicks":10,"impressions":100,"ctr":0.1,"position":4.5}`, d)
	}
	return `"rows":[` + strings.Join(rows, ",") + `]`
}

func runExport(t *testing.T, f *analyticsFake, from, to string) map[string]any {
	t.Helper()
	f.t = t
	f.requests = map[string]int{}
	if f.detail == nil {
		f.detail = func(string, string) int { return 2 }
	}
	fake := newFakeGoogle(t, f)
	api := &API{Client: fake.client(), Tokens: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "AT-1", TokenType: "Bearer"})}
	fields, err := api.Export(context.Background(), "sc-domain:example.com", from, to)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestExport(t *testing.T) {
	settled := []struct {
		name   string
		totals string
		want   any
	}{
		{"first incomplete date given", `{` + totalsRows("2026-11-01", "2026-11-02", "2026-11-03") + `,"metadata":{"first_incomplete_date":"2026-11-03"}}`, "2026-11-02"},
		{"first requested day incomplete", `{` + totalsRows("2026-11-01") + `,"metadata":{"first_incomplete_date":"2026-11-01"}}`, "2026-10-31"},
		{"no rows", `{"responseAggregationType":"byProperty"}`, nil},
		{"trailing days missing without metadata", `{` + totalsRows("2026-11-01", "2026-11-02") + `}`, "2026-11-02"},
	}
	for _, tc := range settled {
		t.Run(tc.name, func(t *testing.T) {
			out := runExport(t, &analyticsFake{totals: tc.totals}, "2026-11-01", "2026-11-03")
			if !reflect.DeepEqual(out["settled_through"], tc.want) {
				t.Fatalf("settled_through = %v, want %v", out["settled_through"], tc.want)
			}
		})
	}

	t.Run("keys, paging, row cap and sitemaps", func(t *testing.T) {
		f := &analyticsFake{
			totals: `{` + totalsRows("2026-11-01", "2026-11-02") + `}`,
			detail: func(day, dims string) int {
				if day == "2026-11-01" && dims == "date,page" {
					return 50000
				}
				return 3
			},
		}
		out := runExport(t, f, "2026-11-01", "2026-11-02")

		keys := make([]string, 0, len(out))
		for k := range out {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		want := []string{"details", "note", "row_cap_reached", "settled_through", "sitemaps", "timezone", "totals"}
		if !reflect.DeepEqual(keys, want) {
			t.Fatalf("keys = %v, want %v", keys, want)
		}
		if out["timezone"] != "America/Los_Angeles" {
			t.Errorf("timezone = %v", out["timezone"])
		}
		if n := len(out["totals"].([]any)); n != 2 {
			t.Errorf("totals rows = %d, want 2", n)
		}
		first := out["totals"].([]any)[0].(map[string]any)
		if first["clicks"] != float64(10) || first["position"] != 4.5 {
			t.Errorf("totals row lost its values: %v", first)
		}

		details := out["details"].(map[string]any)
		if n := len(details["date,page"].([]any)); n != 50003 {
			t.Errorf("date,page rows = %d, want 50003", n)
		}
		if n := len(details["date,page,query"].([]any)); n != 6 {
			t.Errorf("date,page,query rows = %d, want 6", n)
		}
		// Day one of date,page: pages of 25,000, 25,000 and an empty one; every other day and
		// grouping: one page of 3 and an empty one.
		if f.requests["date,page"] != 3+2 || f.requests["date,page,query"] != 2+2 || f.requests["date"] != 1 {
			t.Errorf("requests per grouping = %v", f.requests)
		}

		capped := out["row_cap_reached"].([]any)
		wantCap := []any{map[string]any{"date": "2026-11-01", "dimensions": "date,page"}}
		if !reflect.DeepEqual(capped, wantCap) {
			t.Errorf("row_cap_reached = %v, want %v", capped, wantCap)
		}

		maps := out["sitemaps"].([]any)
		if len(maps) != 1 || maps[0].(map[string]any)["path"] != "https://example.com/sitemap.xml" {
			t.Errorf("sitemaps = %v", maps)
		}
		if !strings.Contains(out["note"].(string), "lower than the totals") {
			t.Errorf("note = %v", out["note"])
		}
	})
}
