package mcp

import "math"

// Budget defaults and caps (tech spec, ADR 6; assumptions to tune).
const (
	DefaultMaxTokens = 1500
	CapMaxTokens     = 4000
	DefaultResults   = 8
	CapResults       = 20
	DefaultReadSpan  = 20
	CharsPerToken    = 4 // char-based estimate (ADR 6)
)

// Tokens estimates the tokens in s.
func Tokens(s string) int { return int(math.Ceil(float64(len([]rune(s))) / CharsPerToken)) }

// clamp returns def when v <= 0, else v capped at max.
func clamp(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// budget accumulates parts until max tokens would be exceeded.
type budget struct {
	max, used int
	parts     []string
}

func newBudget(maxTokens int, header string) *budget {
	b := &budget{max: maxTokens}
	b.add(header)
	return b
}

// add appends s if it fits and reports whether it did.
func (b *budget) add(s string) bool {
	t := Tokens(s)
	if b.used+t > b.max && len(b.parts) > 0 {
		return false
	}
	b.used += t
	b.parts = append(b.parts, s)
	return true
}
