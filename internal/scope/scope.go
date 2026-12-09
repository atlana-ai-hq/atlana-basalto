// Package scope is the fixed namespace scope of one MCP server (ADR 11).
// It is parsed once from flags and cannot be widened afterwards.
package scope

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Shared is the reserved namespace used by IDE agents and shared-mode moons.
const Shared = "shared"

// Valid names: "shared", "moon:<name>", or a custom isolated namespace.
// Lower-case only, so "Shared" or "SHARED" cannot pose as the reserved name.
var reName = regexp.MustCompile(`^(?:moon:)?[a-z0-9][a-z0-9_-]{0,63}$`)

// Scope is immutable: its fields are unexported and accessors return copies.
type Scope struct {
	write string
	read  []string // sorted, deduplicated, always includes write
}

// Parse builds a scope from --write and --read. An empty write means
// "shared". An empty read means only the write namespace.
func Parse(write, read string) (Scope, error) {
	write = strings.TrimSpace(write)
	if write == "" {
		write = Shared
	}
	if err := validate(write); err != nil {
		return Scope{}, fmt.Errorf("--write: %w", err)
	}
	set := map[string]bool{write: true}
	if strings.TrimSpace(read) != "" {
		for _, n := range strings.Split(read, ",") {
			n = strings.TrimSpace(n)
			if err := validate(n); err != nil {
				return Scope{}, fmt.Errorf("--read: %w", err)
			}
			set[n] = true
		}
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return Scope{write: write, read: names}, nil
}

func validate(n string) error {
	switch {
	case n == "":
		return fmt.Errorf("empty namespace")
	case n == "moon:"+Shared:
		return fmt.Errorf("%q: %q is reserved", n, Shared)
	case !reName.MatchString(n):
		return fmt.Errorf("%q: use shared, moon:<name> or a lower-case name ([a-z0-9_-])", n)
	}
	return nil
}

// Write is the namespace this server's agent writes to.
func (s Scope) Write() string { return s.write }

// Namespaces returns a copy of the readable namespaces.
func (s Scope) Namespaces() []string { return append([]string(nil), s.read...) }

// Contains reports whether ns is readable.
func (s Scope) Contains(ns string) bool {
	i := sort.SearchStrings(s.read, ns)
	return i < len(s.read) && s.read[i] == ns
}

// SQL returns "?,?,..." and the args for a `namespace IN (...)` clause.
func (s Scope) SQL() (string, []any) {
	args := make([]any, len(s.read))
	for i, n := range s.read {
		args[i] = n
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(s.read)), ","), args
}

func (s Scope) String() string { return "write=" + s.write + " read=" + strings.Join(s.read, ",") }
