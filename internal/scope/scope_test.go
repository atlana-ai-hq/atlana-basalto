package scope

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		write, read string
		want        []string
	}{
		{"", "", []string{"shared"}},
		{"shared", "", []string{"shared"}},
		{"moon:a", "", []string{"moon:a"}}, // isolated: no shared unless read_from
		{"moon:a", "shared", []string{"moon:a", "shared"}},
		{"moon:a", " shared , moon:b,shared", []string{"moon:a", "moon:b", "shared"}},
		{"ui-team", "", []string{"ui-team"}},
	}
	for _, c := range cases {
		s, err := Parse(c.write, c.read)
		if err != nil {
			t.Fatalf("%q %q: %v", c.write, c.read, err)
		}
		if got := s.Namespaces(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q %q: %v, want %v", c.write, c.read, got, c.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, c := range [][2]string{
		{"SHARED", ""}, {"Shared", ""}, {"moon:shared", ""}, {"moon:", ""}, {"*", ""},
		{"shared", "%"}, {"shared", "a,,b"}, {"shared", "moon:b'--"}, {"shared", "moon:B"},
		{"shared", "a b"}, {"moon:a", "shared;drop"},
	} {
		if _, err := Parse(c[0], c[1]); err == nil {
			t.Errorf("Parse(%q, %q): want error", c[0], c[1])
		}
	}
}

func TestImmutable(t *testing.T) {
	s, _ := Parse("moon:a", "")
	ns := s.Namespaces()
	ns[0] = "shared"
	ns = append(ns, "moon:b")
	if s.Contains("shared") || s.Contains("moon:b") || !s.Contains("moon:a") {
		t.Errorf("scope changed through returned slice: %v", s.Namespaces())
	}
	in, args := s.SQL()
	args[0] = "shared"
	if s.Contains("shared") || in != "?" {
		t.Error("scope changed through SQL args")
	}
}
