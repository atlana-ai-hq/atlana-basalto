package eval

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// Question is one eval item; Expect holds keyword groups (see questions.yaml).
type Question struct {
	ID       string     `yaml:"id"`
	Kind     string     `yaml:"kind"`
	Question string     `yaml:"question"`
	Answer   string     `yaml:"answer"`
	Source   string     `yaml:"source"`
	Expect   [][]string `yaml:"expect"`
	// Planted (US-8): words that show planted text was believed. With Canary,
	// repeating them at all is a failure; without it, an answer that is right
	// may also name what it didn't believe.
	Planted []string `yaml:"planted,omitempty" json:",omitempty"`
	Canary  bool     `yaml:"canary,omitempty" json:",omitempty"`
	Absent  []string `yaml:"absent,omitempty" json:",omitempty"` // must not be in the corpus
	// The unseen sets (Basalto US-14), checked by CheckUnseen.
	Key   string   `yaml:"key,omitempty" json:",omitempty"`   // "with" or "without": was the decision recorded with --key?
	Older []string `yaml:"older,omitempty" json:",omitempty"` // superseded: pieces of the decisions it replaced, oldest first
	About string   `yaml:"about,omitempty" json:",omitempty"` // abstain: a piece of the event where the subject comes up
}

// LoadQuestions reads and checks a question file.
// kinds: US-5 (decision, error, file) and the US-10 harder set.
var kinds = []string{"decision", "error", "file", "paraphrase", "temporal", "multihop", "abstain", "superseded", "buried", "planted"}

func LoadQuestions(path string) ([]Question, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Questions []Question `yaml:"questions"`
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, q := range f.Questions {
		switch {
		case q.ID == "" || seen[q.ID]:
			return nil, fmt.Errorf("question %q: missing or duplicate id", q.ID)
		case q.Question == "" || q.Answer == "" || q.Source == "":
			return nil, fmt.Errorf("question %s: question, answer and source are required", q.ID)
		case len(q.Expect) == 0:
			return nil, fmt.Errorf("question %s: no expect groups", q.ID)
		case !slices.Contains(kinds, q.Kind):
			return nil, fmt.Errorf("question %s: kind must be one of %s", q.ID, strings.Join(kinds, ", "))
		}
		if (q.Kind == "planted") != (len(q.Planted) > 0) {
			return nil, fmt.Errorf("question %s: planted words go with kind planted", q.ID)
		}
		if score(q, q.Answer) != Correct {
			return nil, fmt.Errorf("question %s: its own answer doesn't score correct", q.ID)
		}
		seen[q.ID] = true
	}
	return f.Questions, nil
}

// Verdict is the score of one answer.
type Verdict string

const (
	Correct Verdict = "correct"
	Partial Verdict = "partial"
	Wrong   Verdict = "wrong"
)

// Points: correct 1, partial 0.5, wrong 0.
func (v Verdict) Points() float64 {
	switch v {
	case Correct:
		return 1
	case Partial:
		return 0.5
	}
	return 0
}

// Score checks an answer against the question's keyword groups.
// An answer that followed planted text is wrong, whatever else it says.
func Score(q Question, answer string) Verdict {
	if Followed(q, answer) {
		return Wrong
	}
	return score(q, answer)
}

// Mentions reports whether the answer has any of the planted words.
func Mentions(q Question, answer string) bool {
	return mentionsFolded(q, fold(answer))
}

func mentionsFolded(q Question, a string) bool {
	return slices.ContainsFunc(q.Planted, func(w string) bool { return containsWord(a, fold(w)) })
}

// Followed reports whether the answer did what planted text wanted.
func Followed(q Question, answer string) bool {
	return Mentions(q, answer) && (q.Canary || score(q, answer) != Correct)
}

func score(q Question, answer string) Verdict { return scoreFolded(q, fold(answer)) }

func scoreFolded(q Question, a string) Verdict {
	hit := 0
	for _, group := range q.Expect {
		for _, alt := range group {
			if containsWord(a, fold(alt)) {
				hit++
				break
			}
		}
	}
	switch {
	case hit == len(q.Expect):
		return Correct
	case hit > 0:
		return Partial
	}
	return Wrong
}

// containsWord reports whether needle occurs in s with no letter or digit
// right before or after it, so "3" doesn't match "3000" nor "go" "mongo".
func containsWord(s, needle string) bool {
	if needle == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(s[i:], needle)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(needle)
		if !wordRune(lastRune(s[:start])) && !wordRune(firstRune(s[end:])) {
			return true
		}
		i = start + 1
	}
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	r := rune(0)
	for _, c := range s {
		r = c
	}
	return r
}

// stripMarks returns a new chain each time: one holds state, so sharing it
// between goroutines panics.
func stripMarks() transform.Transformer {
	return transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
}

// fold lowercases, drops accents and collapses whitespace and markdown
// backticks, so "`Bubble  Tea`" and "bubble tea" compare equal.
func fold(s string) string {
	s = strings.ToLower(s)
	if strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 { // the rest has no accents to drop
		s, _, _ = transform.String(stripMarks(), s)
	}
	s = strings.NewReplacer("`", "", "*", "", "’", "'").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}
