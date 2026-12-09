// Command basalto is the Basalto session-memory binary.
package main

import (
	"os"

	"github.com/atlana-ai-hq/atlana-basalto/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
