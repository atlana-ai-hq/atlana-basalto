package cli

import (
	"fmt"
	"io"
	"runtime/debug"
	"strings"
)

const devVersion = "dev"

// Version is set at build time with -ldflags; go install doesn't set it.
var Version = devVersion

// version is what `basalto version` and the MCP server report, so other
// products can tell which basalto they talk to.
func version() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Version
	}
	return resolveVersion(Version, bi.Main.Version)
}

// resolveVersion prefers the stamped version, then the module version Go
// records: v0.2.0 with go install, a pseudo-version in a checkout.
func resolveVersion(stamped, module string) string {
	if stamped != devVersion || module == "" || module == "(devel)" {
		return stamped
	}
	return strings.TrimPrefix(module, "v")
}

func runVersion(_ []string, _ io.Reader, stdout, _ io.Writer) int {
	fmt.Fprintln(stdout, "basalto", version())
	return ExitOK
}
