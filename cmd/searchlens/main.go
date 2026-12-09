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
	"time"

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
