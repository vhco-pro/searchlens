package bing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/export"
)

// stamp writes a date the way Bing does: midnight Pacific as /Date(ms-0700)/ or /Date(ms-0800)/.
func stamp(t *testing.T, date string) string {
	t.Helper()
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skip("no time zone data")
	}
	d, err := time.ParseInLocation("2006-01-02", date, la)
	if err != nil {
		t.Fatal(err)
	}
	_, off := d.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf(`/Date(%d%s%02d%02d)/`, d.UnixMilli(), sign, off/3600, off%3600/60)
}

type mapHost struct{ target string }

func (m mapHost) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(m.target)
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, u.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func TestBing(t *testing.T) {
	dates := []string{"2026-10-30", "2026-11-01", "2026-11-03", "2026-11-04", "2026-11-20"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != "BING-KEY" || q.Get("siteUrl") != "https://example.com/" {
			t.Errorf("query = %v", q)
		}
		// Bing names the page column Query in GetPageStats too.
		const field = "Query"
		switch r.URL.Path {
		case "/webmaster/api.svc/json/GetQueryStats", "/webmaster/api.svc/json/GetPageStats":
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		rows := ""
		for i, d := range dates {
			if i > 0 {
				rows += ","
			}
			rows += fmt.Sprintf(`{"__type":"QueryStats:#Microsoft.Bing.Webmaster.Api","%s":"q%d","Clicks":%d,"Impressions":%d,"AvgClickPosition":-1,"AvgImpressionPosition":5,"Date":"%s"}`, field, i, i, i*10, stamp(t, d))
		}
		_, _ = io.WriteString(w, `{"d":[`+rows+`]}`)
	}))
	defer srv.Close()

	c := export.NewClient(mapHost{srv.URL})
	api := &API{Client: c, Key: "BING-KEY"}

	run := func(from, to string) map[string]any {
		t.Helper()
		fields, err := api.Export(context.Background(), "https://example.com/", from, to)
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		raw, _ := json.Marshal(fields)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Run("rows inside the range", func(t *testing.T) {
		out := run("2026-11-01", "2026-11-03")
		for _, k := range []string{"query_stats", "page_stats"} {
			rows := out[k].([]any)
			if len(rows) != 2 {
				t.Fatalf("%s = %d rows, want 2 (11-01 and 11-03)", k, len(rows))
			}
			if rows[0].(map[string]any)["Impressions"] != float64(10) {
				t.Errorf("%s first row changed: %v", k, rows[0])
			}
		}
		if out["finality"] != "unknown" {
			t.Errorf("finality = %v", out["finality"])
		}
		if out["latest_date"] != "2026-11-03" {
			t.Errorf("latest_date = %v, want 2026-11-03 despite newer rows outside the range", out["latest_date"])
		}
	})

	t.Run("no rows in the range", func(t *testing.T) {
		out := run("2026-11-10", "2026-11-12")
		if len(out["query_stats"].([]any)) != 0 || len(out["page_stats"].([]any)) != 0 {
			t.Errorf("rows = %v", out)
		}
		if out["latest_date"] != nil {
			t.Errorf("latest_date = %v, want null", out["latest_date"])
		}
	})
}

func TestSiteURL(t *testing.T) {
	cases := []struct{ site, override, want string }{
		{"sc-domain:example.com", "", "https://example.com/"},
		{"https://example.com/pets/", "", "https://example.com/pets/"},
		{"sc-domain:example.com", "https://www.example.com/", "https://www.example.com/"},
	}
	for _, tc := range cases {
		if got := SiteURL(tc.site, tc.override); got != tc.want {
			t.Errorf("SiteURL(%q, %q) = %q, want %q", tc.site, tc.override, got, tc.want)
		}
	}
}
