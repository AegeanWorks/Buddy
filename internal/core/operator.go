package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	GoalTextMaxRunes   = 200
	MemoryTextMaxRunes = 500
	OperatorIDMaxLen   = 64
)

// ValidOperatorID mirrors the operator CLI ID contract: 1-64 ASCII letters,
// digits, '.', '_' or '-'.
func ValidOperatorID(id string) bool {
	if len(id) < 1 || len(id) > OperatorIDMaxLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func cleanOperatorText(s string, maxRunes int) (string, bool) {
	if !utf8.ValidString(s) {
		return "", false
	}
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxRunes {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return s, true
}

// CleanGoalText trims and validates operator goal text (1-200 runes, no
// control characters).
func CleanGoalText(s string) (string, bool) { return cleanOperatorText(s, GoalTextMaxRunes) }

// CleanMemoryText trims and validates operator memory text (1-500 runes, no
// control characters).
func CleanMemoryText(s string) (string, bool) { return cleanOperatorText(s, MemoryTextMaxRunes) }

// ValidGoalText reports whether s is already in the canonical operator goal
// text form (trimmed, non-empty, bounded, no control characters).
func ValidGoalText(s string) bool {
	c, ok := CleanGoalText(s)
	return ok && c == s
}

// ValidMemoryText reports whether s is already in the canonical operator memory
// text form.
func ValidMemoryText(s string) bool {
	c, ok := CleanMemoryText(s)
	return ok && c == s
}
