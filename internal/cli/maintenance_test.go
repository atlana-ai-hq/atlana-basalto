package cli

import (
	"strings"
	"testing"
)

func TestPurgeAndDoctorOnEmptyDB(t *testing.T) {
	if code, out, errOut := run("purge"); code != ExitOK || !strings.Contains(out, "purged 0 session") {
		t.Fatalf("purge: %d %q %q", code, out, errOut)
	}
	if code, out, _ := run("doctor"); code != ExitOK || !strings.Contains(out, "ok:") {
		t.Fatalf("doctor: %d %q", code, out)
	}
}

func TestPurgeFlags(t *testing.T) {
	if code, _, _ := run("purge", "--all"); code != ExitUsage {
		t.Fatalf("--all alone: %d", code)
	}
	if code, out, _ := run("purge", "--set-retention", "7", "--namespace", "moon:a"); code != ExitOK || !strings.Contains(out, "moon:a: 7 days") {
		t.Fatalf("set-retention: %d %q", code, out)
	}
	if code, _, _ := run("purge", "--set-retention", "-1"); code != ExitUsage {
		t.Fatalf("negative days: %d", code)
	}
	if code, _, _ := run("purge", "--namespace", "moon:a", "--all"); code != ExitOK {
		t.Fatalf("namespace --all: %d", code)
	}
}
