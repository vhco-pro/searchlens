package export

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// SchemaVersion is the shape of every file a run writes. Bump it when a file's shape changes.
const SchemaVersion = 1

// Source fetches one file's fields. A nil error is status ok. Any other error is a gap with its fixed
// reason, keeping the fields when there are any, except a local failure, which stops the run.
type Source struct {
	Name  string
	Fetch func(ctx context.Context) (map[string]any, error)
}

// Run writes one run directory, <Out>/<site slug>/<UTC timestamp>/.
type Run struct {
	Out      string
	Site     string
	From, To string
	Settings map[string]any
	Log      io.Writer
	Now      func() time.Time
}

type sourceStatus struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// fine are the gap reasons that still let a run exit 0.
var fine = map[string]bool{"not configured": true, "no CrUX data": true}

var unsafeSlug = regexp.MustCompile(`[^A-Za-z0-9.-]+`)

// Slug turns a property into a readable, collision-resistant directory name.
func Slug(site string) string {
	base := strings.Trim(unsafeSlug.ReplaceAllString(site, "-"), "-")
	sum := sha256.Sum256([]byte(site))
	id := fmt.Sprintf("%x", sum[:4])
	if base == "" {
		return id
	}
	return base + "-" + id
}

// Execute runs every source in turn and writes its file, then run.json. It returns the run directory
// and the exit code. A local failure returns an error and exit code 1 without writing run.json.
func (r Run) Execute(ctx context.Context, sources []Source) (string, int, error) {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	log := r.Log
	if log == nil {
		log = io.Discard
	}
	parent := filepath.Join(r.Out, Slug(r.Site))
	dir := filepath.Join(parent, now().UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", 1, fmt.Errorf("creating %s: %w", parent, err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if os.IsExist(err) {
			return "", 1, fmt.Errorf("%s already exists; another run started in the same second", dir)
		}
		return "", 1, fmt.Errorf("creating %s: %w", dir, err)
	}

	statuses := map[string]sourceStatus{}
	code := 0
	for _, s := range sources {
		fields, err := s.Fetch(ctx)
		if IsLocal(err) {
			return dir, 1, err
		}
		st := sourceStatus{Status: "ok"}
		if err != nil {
			st = sourceStatus{Status: "gap", Reason: Reason(err)}
			if !fine[st.Reason] {
				code = 1
			}
		}
		file := map[string]any{}
		for k, v := range fields {
			file[k] = v
		}
		for k, v := range r.header(s.Name, now()) {
			file[k] = v
		}
		file["status"] = st.Status
		if st.Reason != "" {
			file["reason"] = st.Reason
		}
		if err := writeJSON(filepath.Join(dir, s.Name+".json"), file); err != nil {
			return dir, 1, err
		}
		statuses[s.Name] = st
		if st.Reason != "" {
			fmt.Fprintf(log, "%s: gap (%s)\n", s.Name, st.Reason)
		} else {
			fmt.Fprintf(log, "%s: ok\n", s.Name)
		}
		if st.Reason == "sign-in expired" {
			fmt.Fprintln(log, "Google sign-in expired: run `searchlens auth google --client <file>` to sign in again.")
		}
	}

	run := r.header("run", now())
	delete(run, "source")
	run["sources"] = statuses
	if err := writeJSON(filepath.Join(dir, "run.json"), run); err != nil {
		return dir, 1, err
	}
	names := make([]string, 0, len(statuses))
	for n := range statuses {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(log, "wrote %s (%s)\n", dir, strings.Join(names, ", "))
	return dir, code, nil
}

func (r Run) header(source string, at time.Time) map[string]any {
	h := map[string]any{
		"schema_version": SchemaVersion,
		"source":         source,
		"site":           r.Site,
		"fetched_at":     at.UTC().Format(time.RFC3339),
	}
	if r.From != "" {
		h["from"], h["to"] = r.From, r.To
	}
	if len(r.Settings) > 0 {
		h["settings"] = r.Settings
	}
	return h
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	return WriteFile(path, append(raw, '\n'), 0o644)
}
