// Command searchlens saves read-only Search Console, Bing Webmaster and CrUX data as dated JSON files.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/vhco-pro/searchlens/internal/bing"
	"github.com/vhco-pro/searchlens/internal/crux"
	"github.com/vhco-pro/searchlens/internal/export"
	"github.com/vhco-pro/searchlens/internal/google"
)

const usage = `usage:
  searchlens auth google --client <file>
  searchlens export --site <property> --from <date> --to <date> [--out <dir>] [--bing-site <url>] [--origin <origin>]
  searchlens inspect --site <property> --url <url> [--url ...] [--out <dir>]
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "auth":
		return authCmd(args[1:], stdout, stderr)
	case "export":
		return exportCmd(args[1:], stderr)
	case "inspect":
		return inspectCmd(args[1:], stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n%s", args[0], usage)
		return 2
	}
}

func authCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "google" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("auth google", flag.ContinueOnError)
	fs.SetOutput(stderr)
	client := fs.String("client", "", "OAuth desktop client JSON file")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *client == "" {
		fmt.Fprintln(stderr, "--client is required")
		return 2
	}
	store, err := google.DefaultStore()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	l := google.Login{ClientFile: *client, Store: store, HTTP: export.NewClient(nil).HTTP, Open: openBrowser, Out: stdout}
	if err := l.Run(ctx); err != nil {
		fmt.Fprintf(stderr, "sign-in failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Signed in. The token is in %s.\n", store.TokenPath())
	return 0
}

// googleAPI returns the Google source's API, or ErrNotConfigured when nobody has signed in.
func googleAPI(ctx context.Context, c *export.Client) (*google.API, error) {
	store, err := google.DefaultStore()
	if err != nil {
		return nil, export.ErrNotConfigured
	}
	ts, err := store.TokenSource(ctx, c.HTTP)
	if err != nil {
		return nil, err
	}
	return &google.API{Client: c, Tokens: ts}, nil
}

func exportCmd(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	site := fs.String("site", "", "Search Console property, such as sc-domain:example.com")
	from := fs.String("from", "", "first day, YYYY-MM-DD")
	to := fs.String("to", "", "last day, YYYY-MM-DD")
	out := fs.String("out", "exports", "output directory")
	bingSite := fs.String("bing-site", "", "Bing site URL (default derived from --site)")
	originFlag := fs.String("origin", "", "CrUX origin (default derived from --site)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *site == "" || *from == "" || *to == "" {
		fmt.Fprintln(stderr, "--site, --from and --to are required")
		return 2
	}
	if err := checkRange(*from, *to); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	origin, err := crux.Origin(*site, *originFlag)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	siteURL := bing.SiteURL(*site, *bingSite)
	c := export.NewClient(nil)
	sources := []export.Source{
		{Name: "google", Fetch: func(ctx context.Context) (map[string]any, error) {
			api, err := googleAPI(ctx, c)
			if err != nil {
				return nil, err
			}
			return api.Export(ctx, *site, *from, *to)
		}},
		{Name: "bing", Fetch: func(ctx context.Context) (map[string]any, error) {
			key := os.Getenv("BING_API_KEY")
			if key == "" {
				return nil, export.ErrNotConfigured
			}
			return (&bing.API{Client: c, Key: key}).Export(ctx, siteURL, *from, *to)
		}},
		{Name: "crux", Fetch: func(ctx context.Context) (map[string]any, error) {
			key := os.Getenv("CRUX_API_KEY")
			if key == "" {
				return nil, export.ErrNotConfigured
			}
			return (&crux.API{Client: c, Key: key}).Export(ctx, origin)
		}},
	}
	r := export.Run{
		Out: *out, Site: *site, From: *from, To: *to, Log: stderr,
		Settings: map[string]any{"bing_site": siteURL, "origin": origin},
	}
	_, code, err := r.Execute(context.Background(), sources)
	return finish(stderr, code, err)
}

type urlList []string

func (u *urlList) String() string     { return strings.Join(*u, ",") }
func (u *urlList) Set(v string) error { *u = append(*u, v); return nil }

func inspectCmd(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	site := fs.String("site", "", "Search Console property")
	out := fs.String("out", "exports", "output directory")
	var urls urlList
	fs.Var(&urls, "url", "URL to inspect (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *site == "" || len(urls) == 0 {
		fmt.Fprintln(stderr, "--site and at least one --url are required")
		return 2
	}
	c := export.NewClient(nil)
	c.Retries = 0
	sources := []export.Source{{Name: "inspect", Fetch: func(ctx context.Context) (map[string]any, error) {
		api, err := googleAPI(ctx, c)
		if err != nil {
			return nil, err
		}
		return api.Inspect(ctx, *site, urls)
	}}}
	r := export.Run{Out: *out, Site: *site, Log: stderr}
	_, code, err := r.Execute(context.Background(), sources)
	return finish(stderr, code, err)
}

func finish(stderr io.Writer, code int, err error) int {
	if err != nil {
		fmt.Fprintf(stderr, "searchlens: %v\n", err)
	}
	return code
}

func checkRange(from, to string) error {
	f, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return fmt.Errorf("--from %q is not a YYYY-MM-DD date", from)
	}
	t, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return fmt.Errorf("--to %q is not a YYYY-MM-DD date", to)
	}
	if t.Before(f) {
		return fmt.Errorf("--to %s is before --from %s", to, from)
	}
	return nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
