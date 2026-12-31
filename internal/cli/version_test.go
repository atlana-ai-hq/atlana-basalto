package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	for _, c := range []struct{ stamped, module, want string }{
		{"0.2.0", "v0.1.0", "0.2.0"},    // a stamped build wins
		{devVersion, "v0.2.0", "0.2.0"}, // go install ...@v0.2.0
		{devVersion, "(devel)", "dev"},  // go run, go test
		{devVersion, "", "dev"},         // no build info
		{devVersion, "v0.2.1-0.20261231000000-abcdef123456", "0.2.1-0.20261231000000-abcdef123456"},
	} {
		if got := resolveVersion(c.stamped, c.module); got != c.want {
			t.Errorf("resolveVersion(%q, %q) = %q, want %q", c.stamped, c.module, got, c.want)
		}
	}
}

// The command and the MCP server say the same version.
func TestVersionIsReported(t *testing.T) {
	old := Version
	Version = "9.8.7"
	defer func() { Version = old }()
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "basalto.db"))
	for _, arg := range []string{"version", "--version"} {
		var out bytes.Buffer
		if code := Run([]string{arg}, strings.NewReader(""), &out, &out); code != ExitOK || out.String() != "basalto 9.8.7\n" {
			t.Errorf("%s: exit %d, %q", arg, code, out.String())
		}
	}
	var out, errOut bytes.Buffer
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"
	if code := Run([]string{"mcp"}, strings.NewReader(in), &out, &errOut); code != ExitOK {
		t.Fatalf("mcp: exit %d, %s", code, errOut.String())
	}
	var r struct {
		Result struct {
			ServerInfo struct{ Version string }
		}
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Result.ServerInfo.Version != "9.8.7" {
		t.Errorf("serverInfo %+v %v", r, err)
	}
}
