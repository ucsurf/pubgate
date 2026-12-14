// Command pubgate checks GitHub Actions publish workflows for gaps that let
// one stolen push release a package.
package main

import (
	"os"

	"github.com/ucsurf/pubgate/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
