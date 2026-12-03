// Package subjects validates and matches NATS subject patterns.
package subjects

import (
	"fmt"
	"strings"
	"unicode"
)

// ValidatePattern reports whether pattern is a valid NATS subject pattern.
// A pattern is dot-separated non-empty tokens. Wildcards must be whole tokens:
// * matches exactly one token, and > matches the rest and must be the last.
func ValidatePattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("subject pattern is empty")
	}

	tokens := strings.Split(pattern, ".")
	for index, token := range tokens {
		if token == "" {
			return fmt.Errorf("subject pattern %q has an empty token", pattern)
		}
		if strings.IndexFunc(token, unicode.IsSpace) >= 0 {
			return fmt.Errorf("subject pattern %q contains whitespace", pattern)
		}

		switch token {
		case "*":
			continue
		case ">":
			if index != len(tokens)-1 {
				return fmt.Errorf("subject pattern %q has > before the end", pattern)
			}
			continue
		}

		if strings.Contains(token, "*") {
			return fmt.Errorf("subject pattern %q has * inside token %q", pattern, token)
		}
		if strings.Contains(token, ">") {
			return fmt.Errorf("subject pattern %q has > inside token %q", pattern, token)
		}
	}

	return nil
}

// Match reports whether subject matches pattern.
func Match(pattern, subject string) bool {
	if ValidatePattern(pattern) != nil || !validSubject(subject) {
		return false
	}

	patternTokens := strings.Split(pattern, ".")
	subjectTokens := strings.Split(subject, ".")

	for index, token := range patternTokens {
		if token == ">" {
			return len(subjectTokens) > index
		}
		if index >= len(subjectTokens) {
			return false
		}
		if token != "*" && token != subjectTokens[index] {
			return false
		}
	}

	return len(patternTokens) == len(subjectTokens)
}

func validSubject(subject string) bool {
	if subject == "" {
		return false
	}

	for _, token := range strings.Split(subject, ".") {
		if token == "" || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return true
}

// AddPattern returns patterns with pattern added once, preserving order.
func AddPattern(patterns []string, pattern string) []string {
	updated := make([]string, 0, len(patterns)+1)
	seen := make(map[string]struct{}, len(patterns)+1)

	add := func(value string) {
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		updated = append(updated, value)
	}

	for _, existing := range patterns {
		add(existing)
	}
	add(pattern)

	return updated
}
