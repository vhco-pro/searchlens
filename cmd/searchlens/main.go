// Command searchlens saves read-only Search Console, Bing Webmaster and CrUX data as dated JSON files.
package main

import (
	"fmt"
	"io"
	"os"
)

const usage = `usage:
  searchlens auth google --client <file>
  searchlens export --site <property> --from <date> --to <date> [--out <dir>] [--bing-site <url>] [--origin <origin>]
  searchlens inspect --site <property> --url <url> [--url ...] [--out <dir>]
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, _, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	fmt.Fprintf(stderr, "unknown command %q\n%s", args[0], usage)
	return 2
}
