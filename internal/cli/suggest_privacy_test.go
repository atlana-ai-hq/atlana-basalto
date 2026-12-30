package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// `suggest` and its draft are files people share. Rows written before a
// redaction rule existed must not reach them with the secret, and another
// namespace's patterns must not reach them at all.
func TestSuggestLeaksNoSecretNorOtherNamespace(t *testing.T) {
	const token = "ghp_" + "CANARYcanaryCANARYcanaryCANARY012345"
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "b.db"))
	st, err := store.Open(context.Background(), DBPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"shared", "moon:x"} {
		for i := 0; i < 2; i++ {
			msg := "error: cannot push " + ns[len(ns)-1:] + " " + token
			path := "/w/" + token + "/a`\n# b.go"
			for j, r := range []store.Record{
				{Kind: "error", Text: msg, Error: &store.ErrorInfo{Message: msg, Signature: "s"}},
				{Kind: "file_touch", Text: path, Files: []store.File{{Path: path, Op: "edit"}}},
			} {
				r.Namespace, r.Agent, r.Source, r.SessionExt = ns, "claude", "hook", fmt.Sprint("s", i)
				r.ProjectPath, r.TS, r.DedupeKey = "/w/"+token, fmt.Sprintf("2026-12-0%dT00:00:0%dZ", i+1, j), fmt.Sprint(j)
				if _, err := st.Insert(context.Background(), r); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	st.Close()
	out := t.TempDir()
	_, list, _ := run("suggest")
	if code, _, errOut := run("suggest", "--draft", "1", "--out", out); code != ExitOK {
		t.Fatal(errOut)
	}
	drafts, _ := filepath.Glob(filepath.Join(out, "*", "SKILL.md"))
	if len(drafts) != 1 {
		t.Fatalf("drafts = %v", drafts)
	}
	draft, _ := os.ReadFile(drafts[0])
	for name, text := range map[string]string{"list": list, "draft": string(draft), "draft name": drafts[0]} {
		if strings.Contains(strings.ToLower(text), "canary") || strings.Contains(text, "\n# b.go") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
	if !strings.Contains(list, "1 pattern(s)") {
		t.Errorf("want only the shared pattern:\n%s", list)
	}
}
