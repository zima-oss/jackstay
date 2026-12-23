// Command jst-release-notes prints the description of a jackstay release (internal/releasenotes):
// .github/workflows/release.yml runs it with `go run ./cmd/jst-release-notes TAG`, the published
// tags on standard input. It is not installed.
package main

import (
	"os"

	"github.com/zima-oss/jackstay/internal/releasenotes"
)

func main() {
	os.Exit(releasenotes.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
