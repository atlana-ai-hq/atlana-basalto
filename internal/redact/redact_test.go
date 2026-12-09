package redact

import (
	"strings"
	"testing"
)

const (
	ghToken = "ghp_" + "abcdefghijklmnopqrstuvwxyzABCDEFGHIJ"
	awsKey  = "AKIA" + "ABCDEFGHIJKLMNOP"
	jwtTok  = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
	pemKey  = "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAx\nabc\n-----END RSA PRIVATE KEY-----"
)

func TestRules(t *testing.T) {
	cases := []struct {
		name, in, secret, rule string
	}{
		{"github classic", "token is " + ghToken + " ok", ghToken, "github_token"},
		{"github fine-grained", "github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "github_token"},
		{"aws key id", "id=" + awsKey, awsKey, "aws_access_key_id"},
		{"jwt", "cookie " + jwtTok, jwtTok, "jwt"},
		{"bearer", "Authorization: Bearer abcdef0123456789xyz", "abcdef0123456789xyz", "bearer_token"},
		{"pem", "key:\n" + pemKey + "\nend", "MIIEowIBAAKCAQEAx", "pem_private_key"},
		{"url creds", "git clone https://celo:hunter2pass@github.com/x/y", "hunter2pass", "url_credentials"},
		{"env upper", "export OPENAI_API_KEY=sk-live-123456789", "sk-live-123456789", "secret_assignment"},
		{"env quoted", `DB_PASSWORD="correct horse battery"`, "correct horse battery", "secret_assignment"},
		{"yaml lower", "api_key: 9f8e7d6c5b4a", "9f8e7d6c5b4a", "secret_assignment"},
		{"json", `{"client_secret": "s3cr3tvalue"}`, "s3cr3tvalue", "secret_assignment"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, hits := Text(c.in)
			if strings.Contains(out, c.secret) {
				t.Fatalf("secret leaked: %q", out)
			}
			if !strings.Contains(out, Placeholder(c.rule)) {
				t.Errorf("want %s placeholder in %q", c.rule, out)
			}
			found := false
			for _, h := range hits {
				if h.Rule == c.rule && h.Count > 0 {
					found = true
				}
			}
			if !found {
				t.Errorf("hits %v missing %s", hits, c.rule)
			}
		})
	}
}

func TestFalsePositives(t *testing.T) {
	for _, in := range []string{
		"keyboard layout: abnt2-brazil",
		"tokenizer=unicode61 remove_diacritics",
		"the monkey ate a banana",
		"ghp_short is not a token",
		"see https://github.com/atlana-ai-hq/atlana-basalto",
		"Bearer token goes in the header",
		"password: abc", // value shorter than 6
		"AKIA is the AWS prefix",
		"Tomamos a decisão de usar SQLite",
	} {
		if out, hits := Text(in); out != in || len(hits) != 0 {
			t.Errorf("%q changed to %q (%v)", in, out, hits)
		}
	}
}

func TestCountsAndNoDoubleRedaction(t *testing.T) {
	in := "GITHUB_TOKEN=" + ghToken + " and again " + ghToken
	out, hits := Text(in)
	if strings.Contains(out, ghToken) {
		t.Fatal("leak")
	}
	if len(hits) != 1 || hits[0] != (Hit{"github_token", 2}) {
		t.Errorf("hits = %v", hits)
	}
}

func TestSecretInErrorMessage(t *testing.T) {
	msg := "fatal: Authentication failed for 'https://celo:" + ghToken + "@github.com/x/y.git/'\nAWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	out, _ := Text(msg)
	for _, s := range []string{ghToken, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"} {
		if strings.Contains(out, s) {
			t.Errorf("leak %q in %q", s, out)
		}
	}
	if !strings.Contains(out, "Authentication failed") {
		t.Errorf("message context lost: %q", out)
	}
}

func TestDeniedPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/p/.env": true, "/p/.env.local": true, "/home/u/.ssh/id_rsa": true, "id_ed25519": true,
		"/p/certs/server.pem": true, "/home/u/.npmrc": true, "/home/u/.aws/credentials": true,
		"/p/main.go": false, "/p/environment.md": false, "/p/keys.go": false,
	} {
		if got := DeniedPath(p); got != want {
			t.Errorf("DeniedPath(%q) = %v", p, got)
		}
	}
}

func TestCap(t *testing.T) {
	if s, tr := Cap("short"); s != "short" || tr {
		t.Fatal("short text changed")
	}
	big := "HEAD" + strings.Repeat("çx", 6000) + "TAIL"
	s, tr := Cap(big)
	if !tr || len(s) > MaxBytes {
		t.Fatalf("truncated=%v len=%d", tr, len(s))
	}
	if !strings.HasPrefix(s, "HEAD") || !strings.HasSuffix(s, "TAIL") || !strings.Contains(s, "[truncated") {
		t.Error("head/tail/marker missing")
	}
}
