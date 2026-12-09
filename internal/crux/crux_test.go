package crux

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/vhco-pro/searchlens/internal/export"
)

type mapHost struct{ target string }

func (m mapHost) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(m.target)
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, u.Host
	return http.DefaultTransport.RoundTrip(r2)
}

const period = `{"firstDate":{"year":2026,"month":11,"day":9},"lastDate":{"year":2026,"month":12,"day":6}}`

func TestOrigin(t *testing.T) {
	cases := []struct {
		site, override, want string
		refused              bool
	}{
		{site: "sc-domain:example.com", want: "https://example.com"},
		{site: "https://example.com/pets/", want: "https://example.com"},
		{site: "sc-domain:example.com", override: "https://www.example.com", want: "https://www.example.com"},
		{site: "sc-domain:example.com", override: "https://www.example.com/", want: "https://www.example.com"},
		{site: "sc-domain:example.com", override: "https://example.com/pets", refused: true},
		{site: "sc-domain:example.com", override: "https://example.com?a=1", refused: true},
		{site: "sc-domain:example.com", override: "https://example.com#top", refused: true},
		{site: "sc-domain:example.com", override: "example.com", refused: true},
	}
	for _, tc := range cases {
		got, err := Origin(tc.site, tc.override)
		if tc.refused {
			if err == nil {
				t.Errorf("Origin(%q, %q) = %q, want refused", tc.site, tc.override, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("Origin(%q, %q) = %q, %v; want %q", tc.site, tc.override, got, err, tc.want)
		}
	}
}

func TestCrUX(t *testing.T) {
	serve := func(t *testing.T, reply func(formFactor string) (int, string)) *API {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/records:queryRecord" || r.URL.Query().Get("key") != "CRUX-KEY" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			var b struct {
				Origin     string `json:"origin"`
				FormFactor string `json:"formFactor"`
			}
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b.Origin != "https://example.com" {
				t.Errorf("origin = %q", b.Origin)
			}
			code, body := reply(b.FormFactor)
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(srv.Close)
		c := export.NewClient(mapHost{srv.URL})
		c.Backoff = func(int) time.Duration { return 0 }
		return &API{Client: c, Key: "CRUX-KEY"}
	}
	notFound := `{"error":{"code":404,"message":"chrome ux report data not found","status":"NOT_FOUND"}}`
	record := `{"record":{"key":{"origin":"https://example.com"},"metrics":{"largest_contentful_paint":{"percentiles":{"p75":2100}}},"collectionPeriod":` + period + `}}`

	decode := func(t *testing.T, fields map[string]any) map[string]any {
		raw, _ := json.Marshal(fields)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Run("all devices and phone with a desktop 404", func(t *testing.T) {
		api := serve(t, func(ff string) (int, string) {
			if ff == "DESKTOP" {
				return 404, notFound
			}
			return 200, record
		})
		fields, err := api.Export(context.Background(), "https://example.com")
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		out := decode(t, fields)
		if out["origin"] != "https://example.com" {
			t.Errorf("origin = %v", out["origin"])
		}
		views := out["views"].(map[string]any)
		for _, v := range []string{"ALL", "PHONE"} {
			view := views[v].(map[string]any)
			if view["status"] != "ok" || view["metrics"] == nil {
				t.Errorf("%s = %v", v, view)
			}
			cp, _ := json.Marshal(view["collectionPeriod"])
			var want any
			_ = json.Unmarshal([]byte(period), &want)
			wantRaw, _ := json.Marshal(want)
			if string(cp) != string(wantRaw) {
				t.Errorf("%s collection period = %s, want CrUX's own %s", v, cp, wantRaw)
			}
		}
		if d := views["DESKTOP"].(map[string]any); d["status"] != "no_data" {
			t.Errorf("DESKTOP = %v, want no_data", d)
		}
	})

	t.Run("a failed view is a gap while the others keep their data", func(t *testing.T) {
		asked := map[string]int{}
		api := serve(t, func(ff string) (int, string) {
			asked[ff]++
			switch ff {
			case "PHONE":
				return 503, `{"error":{"code":503}}`
			case "DESKTOP":
				return 404, notFound
			}
			return 200, record
		})
		fields, err := api.Export(context.Background(), "https://example.com")
		if err != nil {
			t.Fatalf("export: %v, want ok because ALL has data", err)
		}
		views := decode(t, fields)["views"].(map[string]any)
		if v := views["ALL"].(map[string]any); v["status"] != "ok" || v["metrics"] == nil {
			t.Errorf("ALL = %v", v)
		}
		if v := views["PHONE"].(map[string]any); v["status"] != "gap" || v["reason"] != "http 503" || v["metrics"] != nil {
			t.Errorf("PHONE = %v, want an http 503 gap", v)
		}
		if v := views["DESKTOP"].(map[string]any); v["status"] != "no_data" {
			t.Errorf("DESKTOP = %v", v)
		}
		if asked["PHONE"] != 4 || asked["DESKTOP"] != 1 {
			t.Errorf("requests = %v, want PHONE 4 and DESKTOP 1", asked)
		}
	})

	t.Run("every view 404 is no CrUX data", func(t *testing.T) {
		api := serve(t, func(string) (int, string) { return 404, notFound })
		_, err := api.Export(context.Background(), "https://example.com")
		if export.Reason(err) != "no CrUX data" {
			t.Fatalf("reason = %q, want no CrUX data", export.Reason(err))
		}
	})

	t.Run("another failure is a gap", func(t *testing.T) {
		api := serve(t, func(string) (int, string) { return 403, `{"error":{"message":"API key CRUX-KEY not valid"}}` })
		_, err := api.Export(context.Background(), "https://example.com")
		if export.Reason(err) != "http 403" {
			t.Fatalf("reason = %q, want http 403", export.Reason(err))
		}
	})
}
