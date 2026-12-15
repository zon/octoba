package subjects

import (
	"slices"
	"strings"
	"testing"
)

func TestValidatePattern(t *testing.T) {
	tests := []struct {
		name     string
		pattern  string
		wantErr  bool
		contains string
	}{
		{name: "literal", pattern: "orders.created"},
		{name: "single token wildcard", pattern: "orders.*"},
		{name: "rest wildcard", pattern: "orders.>"},
		{name: "single wildcard only", pattern: "*"},
		{name: "rest wildcard only", pattern: ">"},
		{name: "wildcard then rest", pattern: "orders.*.>"},
		{name: "empty", pattern: "", wantErr: true, contains: "empty"},
		{name: "leading empty token", pattern: ".orders", wantErr: true, contains: "empty token"},
		{name: "trailing empty token", pattern: "orders.", wantErr: true, contains: "empty token"},
		{name: "double dot", pattern: "orders..created", wantErr: true, contains: "empty token"},
		{name: "rest before end", pattern: "orders.>.created", wantErr: true, contains: "before the end"},
		{name: "embedded single wildcard", pattern: "orders.*created", wantErr: true, contains: "*"},
		{name: "embedded rest wildcard", pattern: "orders.>created", wantErr: true, contains: ">"},
		{name: "whitespace", pattern: "orders. created", wantErr: true, contains: "whitespace"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePattern(tt.pattern)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ValidatePattern(%q) error = %v", tt.pattern, err)
				}
				return
			}

			if err == nil {
				t.Fatalf("ValidatePattern(%q) error = nil, want an error", tt.pattern)
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("ValidatePattern(%q) error = %q, want it to contain %q", tt.pattern, err, tt.contains)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		subject string
		want    bool
	}{
		{name: "literal matches", pattern: "orders.created", subject: "orders.created", want: true},
		{name: "literal differs", pattern: "orders.created", subject: "orders.shipped"},
		{name: "single wildcard matches one token", pattern: "orders.*", subject: "orders.created", want: true},
		{name: "single wildcard does not match two tokens", pattern: "orders.*", subject: "orders.created.us"},
		{name: "single wildcard does not match zero tokens", pattern: "orders.*", subject: "orders"},
		{name: "rest wildcard matches one token", pattern: "orders.>", subject: "orders.created", want: true},
		{name: "rest wildcard matches many tokens", pattern: "orders.>", subject: "orders.created.us", want: true},
		{name: "rest wildcard does not match zero tokens", pattern: "orders.>", subject: "orders"},
		{name: "single wildcard only", pattern: "*", subject: "orders", want: true},
		{name: "single wildcard only does not match two tokens", pattern: "*", subject: "orders.created"},
		{name: "rest wildcard only matches any subject", pattern: ">", subject: "orders.created.us", want: true},
		{name: "wildcard then rest matches trailing tokens", pattern: "orders.*.>", subject: "orders.created.us", want: true},
		{name: "wildcard then rest needs a trailing token", pattern: "orders.*.>", subject: "orders.created"},
		{name: "empty pattern does not match", pattern: "", subject: "orders.created"},
		{name: "empty subject token does not match", pattern: "orders.>", subject: "orders."},
		{name: "single wildcard subject does not match", pattern: "orders.*", subject: "orders.*"},
		{name: "rest wildcard subject does not match", pattern: "orders.>", subject: "orders.>"},
		{name: "embedded wildcard subject does not match", pattern: "orders.>", subject: "orders.a*b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Match(tt.pattern, tt.subject); got != tt.want {
				t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.subject, got, tt.want)
			}
		})
	}
}

func FuzzMatch(f *testing.F) {
	f.Add("orders.created", "orders.created")
	f.Add("orders.*", "orders.created")
	f.Add("orders.>", "orders.created.us")
	f.Add("", "")
	f.Add("orders.*", "orders.")

	f.Fuzz(func(t *testing.T, pattern, subject string) {
		matched := Match(pattern, subject)
		if !matched {
			return
		}
		if err := ValidatePattern(pattern); err != nil {
			t.Errorf("Match(%q, %q) = true for an invalid pattern: %v", pattern, subject, err)
		}
		if !validSubject(subject) {
			t.Errorf("Match(%q, %q) = true for an invalid subject", pattern, subject)
		}
		if !strings.ContainsAny(pattern, "*>") && pattern != subject {
			t.Errorf("Match(%q, %q) = true for a different literal subject", pattern, subject)
		}
	})
}

func TestReduceFilters(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		want     []string
	}{
		{name: "empty", want: nil},
		{name: "single pattern", patterns: []string{"orders.created"}, want: []string{"orders.created"}},
		{name: "duplicates", patterns: []string{"orders.created", "orders.created"}, want: []string{"orders.created"}},
		{name: "broader wildcard covers a subject", patterns: []string{"orders.created", "orders.*"}, want: []string{"orders.*"}},
		{name: "rest wildcard covers a subject", patterns: []string{"orders.created", "orders.>"}, want: []string{"orders.>"}},
		{name: "bare rest wildcard covers everything", patterns: []string{"orders.created", ">"}, want: []string{">"}},
		{name: "rest wildcard covers a wildcard", patterns: []string{"orders.*", "orders.>"}, want: []string{"orders.>"}},
		{name: "partial overlap stays", patterns: []string{"orders.*", "*.created"}, want: []string{"*.created", "orders.*"}},
		{name: "siblings stay", patterns: []string{"orders.created", "orders.shipped"}, want: []string{"orders.created", "orders.shipped"}},
		{name: "empty pattern is dropped", patterns: []string{"", "orders.created"}, want: []string{"orders.created"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReduceFilters(tt.patterns); !slices.Equal(got, tt.want) {
				t.Errorf("ReduceFilters(%v) = %v, want %v", tt.patterns, got, tt.want)
			}
		})
	}
}

func TestCovers(t *testing.T) {
	tests := []struct {
		name     string
		broader  string
		narrower string
		want     bool
	}{
		{name: "same literal", broader: "orders.created", narrower: "orders.created", want: true},
		{name: "different literal", broader: "orders.created", narrower: "orders.shipped"},
		{name: "single wildcard", broader: "orders.*", narrower: "orders.created", want: true},
		{name: "rest wildcard", broader: "orders.>", narrower: "orders.created.us", want: true},
		{name: "rest wildcard covers one token", broader: "orders.>", narrower: "orders.created", want: true},
		{name: "narrower is broader", broader: "orders.created", narrower: "orders.*"},
		{name: "invalid pattern", broader: "orders..created", narrower: "orders.created"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Covers(tt.broader, tt.narrower); got != tt.want {
				t.Errorf("Covers(%q, %q) = %v, want %v", tt.broader, tt.narrower, got, tt.want)
			}
		})
	}
}

func TestAddPattern(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		pattern  string
		want     []string
	}{
		{name: "adds to an empty list", pattern: "orders.created", want: []string{"orders.created"}},
		{name: "appends a new pattern", patterns: []string{"orders.shipped"}, pattern: "orders.created", want: []string{"orders.shipped", "orders.created"}},
		{name: "keeps an existing pattern in place", patterns: []string{"orders.created", "orders.shipped"}, pattern: "orders.created", want: []string{"orders.created", "orders.shipped"}},
		{name: "removes existing repeats", patterns: []string{"orders.created", "orders.created"}, pattern: "orders.created", want: []string{"orders.created"}},
		{name: "removes repeats from the list", patterns: []string{"orders.created", "orders.shipped", "orders.created"}, pattern: "orders.shipped", want: []string{"orders.created", "orders.shipped"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AddPattern(tt.patterns, tt.pattern)
			if !slices.Equal(got, tt.want) {
				t.Errorf("AddPattern(%v, %q) = %v, want %v", tt.patterns, tt.pattern, got, tt.want)
			}
		})
	}
}
