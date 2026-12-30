package mcp

import (
	"math"
	"strings"
	"unicode/utf8"
)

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

// noteTokens is kept free for the closing hints of a reply.
const noteTokens = 60

// budget accumulates parts, joined by newlines, until max tokens would be
// exceeded. The header and the closing notes are always kept, so a reply is
// at most max tokens, or about 150 when max is smaller than those.
type budget struct {
	max, runes int // runes used, including the newlines between parts
	parts      []string
}

func newBudget(maxTokens int, header string) *budget {
	b := &budget{max: maxTokens - noteTokens}
	b.note(header)
	return b
}

// room is how many runes the next part may have.
func (b *budget) room() int { return b.max*CharsPerToken - b.runes - 1 }

// add appends s if it fits and reports whether it did.
func (b *budget) add(s string) bool {
	if utf8.RuneCountInString(s) > b.room() {
		return false
	}
	b.note(s)
	return true
}

// note appends s even when the budget is spent. Only for short, fixed text.
func (b *budget) note(s string) {
	b.runes += utf8.RuneCountInString(s) + 1
	b.parts = append(b.parts, s)
}

func (b *budget) String() string { return strings.Join(b.parts, "\n") }
