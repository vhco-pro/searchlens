package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/vhco-pro/searchlens/internal/export"
)

const inspectURL = "https://searchconsole.googleapis.com/v1/urlInspection/index:inspect"

type inspection struct {
	URL               string          `json:"url"`
	Status            string          `json:"status"`
	Reason            string          `json:"reason,omitempty"`
	IndexStatusResult json.RawMessage `json:"indexStatusResult,omitempty"`
}

// Inspect asks URL Inspection about each URL in turn and keeps the returned index status. After a
// 429 it stops: that URL and every later one is a quota gap. Give it a client that does not retry.
// The error is the first failure, or nil when every URL has a result.
func (a *API) Inspect(ctx context.Context, site string, urls []string) (map[string]any, error) {
	results := make([]inspection, 0, len(urls))
	var first error
	for i, u := range urls {
		var reply struct {
			InspectionResult struct {
				IndexStatusResult json.RawMessage `json:"indexStatusResult"`
			} `json:"inspectionResult"`
		}
		body := map[string]string{"inspectionUrl": u, "siteUrl": site}
		err := a.call(ctx, http.MethodPost, inspectURL, body, &reply)
		if err == nil {
			results = append(results, inspection{URL: u, Status: "ok", IndexStatusResult: reply.InspectionResult.IndexStatusResult})
			continue
		}
		if export.IsLocal(err) {
			return nil, err
		}
		if first == nil {
			first = err
		}
		reason := export.Reason(err)
		results = append(results, inspection{URL: u, Status: "gap", Reason: reason})
		if reason == "quota" || errors.Is(err, export.ErrSignInExpired) {
			for _, rest := range urls[i+1:] {
				results = append(results, inspection{URL: rest, Status: "gap", Reason: reason})
			}
			break
		}
	}
	return map[string]any{"results": results}, first
}
