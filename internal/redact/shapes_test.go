package redact

import (
	"strings"
	"testing"
)

// Synthetic values only. Each is split so secret scanners don't flag the file.
func TestMoreShapes(t *testing.T) {
	const c = "CANARY0123456789abcdef"
	for _, x := range []struct{ name, in, secret, rule string }{
		{"anthropic", "use sk-" + "ant-api03-" + c, c, "vendor_token"},
		{"openai project", "sk-" + "proj-" + c, c, "vendor_token"},
		{"openai classic", "sk-" + c + c, c, "vendor_token"},
		{"glued to a name", "mcp__" + ghToken + " x_glpat" + "-" + c, ghToken, "github_token"},
		{"glued vendor token", "x_glpat" + "-" + c, c, "vendor_token"},
		{"slack", "xox" + "b-1234567890-" + c, c, "vendor_token"},
		{"google", "AI" + "za" + "SyCANARY0123456789abcdefghijklmnopq", "SyCANARY", "vendor_token"},
		{"gitlab", "glpat" + "-" + c, c, "vendor_token"},
		{"stripe", "sk_" + "live_" + c, c, "vendor_token"},
		{"npm", "npm" + "_" + "CANARYabcdefghijklmnopqrstuvwxyz0123", "CANARYabc", "vendor_token"},
		{"basic header", "Authorization: Basic Y2FuYXJ5OnBhc3M=", "Y2FuYXJ5", "basic_auth"},
		{"curl user", "curl -s -" + "u celo:canarypw9 https://x.dev", "canarypw9", "basic_auth"},
		{"url, no user", "redis://:canarypw9@host:6379/0", "canarypw9", "url_credentials"},
		{"url, token as user", "https://canarytoken0123456@github.com/x/y", "canarytoken", "url_credentials"},
		{"flag", "mysql --password canarypw9 -h db", "canarypw9", "secret_flag"},
		{"flag, long name", "x --api-key 'canary pw 9'", "canary pw 9", "secret_flag"},
		{"title case", "Password: canarypw9", "canarypw9", "secret_assignment"},
		{"portuguese", "a senha: canarypw9", "canarypw9", "secret_assignment"},
		{"camel case", `accessToken: "canarypw9"`, "canarypw9", "secret_assignment"},
		{"camel suffix", "dbPassword=canarypw9", "canarypw9", "secret_assignment"},
		{"escaped json", `{\"password\":\"canarypw9\"}`, "canarypw9", "secret_assignment"},
		{"key block cut short", "-----BEGIN RSA PRIVATE " + "KEY-----\n" + c + "\n" + c, c, "pem_private_key"},
		{"key block, escaped", `-----BEGIN PRIVATE ` + `KEY-----\n` + c + `\n`, c, "pem_private_key"},
	} {
		t.Run(x.name, func(t *testing.T) {
			out, hits := Text(x.in)
			if strings.Contains(out, x.secret) || !strings.Contains(out, Placeholder(x.rule)) {
				t.Errorf("got %q (%v)", out, hits)
			}
			if again, h := Text(out); again != out || len(h) > 0 {
				t.Errorf("not stable: %q -> %q", out, again)
			}
		})
	}
}

func TestMoreFalsePositives(t *testing.T) {
	for _, in := range []string{
		"sk-loading-spinner-container is a class",
		"use --token instead of a file",
		"queryKey: ['todos', id], nextPageToken: cursor",
		"https://marcelo@github.com/x/y",
		"http://localhost:8080/@scope/pkg",
		"the file starts with -----BEGIN RSA PRIVATE KEY----- and that is all",
		"basic internationalization support",
		"curl -sL https://x.dev -o out",
		"/Users/me/project/internal/token/keys.go",
	} {
		if out, hits := Text(in); out != in || len(hits) != 0 {
			t.Errorf("%q changed to %q (%v)", in, out, hits)
		}
	}
}

func TestDeniedPathMore(t *testing.T) {
	for p, want := range map[string]bool{".envrc": true, "/p/prod.env": true, ".ssh/config": true, "/p/env.go": false} {
		if DeniedPath(p) != want {
			t.Errorf("DeniedPath(%q) != %v", p, want)
		}
	}
}

func TestDisplay(t *testing.T) {
	in := "a\x1b[31mred\x07\u202eevil\U000E0041 \u00e7\u00e3o\n\tok 👩‍💻 " + ghToken
	if got, want := Display(in), "a[31mredevil ção\n\tok 👩‍💻 "+Placeholder("github_token"); got != want {
		t.Errorf("got %q", got)
	}
}
