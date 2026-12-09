package google

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"golang.org/x/oauth2"

	"github.com/vhco-pro/searchlens/internal/export"
)

func TestInspect(t *testing.T) {
	asked := map[string]int{}
	fake := newFakeGoogle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/urlInspection/index:inspect" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var b struct {
			InspectionURL string `json:"inspectionUrl"`
			SiteURL       string `json:"siteUrl"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b.SiteURL != "sc-domain:example.com" {
			t.Errorf("siteUrl = %q", b.SiteURL)
		}
		asked[b.InspectionURL]++
		if b.InspectionURL == "https://example.com/b" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"inspectionResult":{"indexStatusResult":{"verdict":"PASS","coverageState":"Submitted and indexed"}}}`)
	}))
	c := fake.client()
	c.Retries = 0
	api := &API{Client: c, Tokens: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "AT-1", TokenType: "Bearer"})}

	urls := []string{"https://example.com/a", "https://example.com/b", "https://example.com/c"}
	fields, err := api.Inspect(context.Background(), "sc-domain:example.com", urls)
	if export.Reason(err) != "quota" {
		t.Fatalf("reason = %q, want quota", export.Reason(err))
	}
	if asked["https://example.com/a"] != 1 || asked["https://example.com/b"] != 1 || asked["https://example.com/c"] != 0 {
		t.Fatalf("requests per URL = %v; want a and b once and c never", asked)
	}

	raw, _ := json.Marshal(fields)
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 3 {
		t.Fatalf("results = %v", out.Results)
	}
	a := out.Results[0]
	if a["url"] != urls[0] || a["status"] != "ok" {
		t.Errorf("first result = %v", a)
	}
	idx, _ := a["indexStatusResult"].(map[string]any)
	if idx["coverageState"] != "Submitted and indexed" || idx["verdict"] != "PASS" {
		t.Errorf("index status not kept as returned: %v", a)
	}
	for i, r := range out.Results[1:] {
		if r["url"] != urls[i+1] || r["status"] != "gap" || r["reason"] != "quota" {
			t.Errorf("result %d = %v, want a quota gap", i+1, r)
		}
	}
}
