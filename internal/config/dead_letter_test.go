package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLoadResolvesDeadLetters(t *testing.T) {
	tests := []struct {
		name         string
		config       string
		wantSubject  string
		wantAttempts int
	}{
		{
			name: "top-level object is the default",
			config: `deadLetter:
  subject: failures.orders
  attempts: 3
triggers:
  orders.created:
    command: [run]
`,
			wantSubject:  "failures.orders",
			wantAttempts: 3,
		},
		{
			name: "top-level string is the default",
			config: `deadLetter: failures.orders
triggers:
  orders.created:
    command: [run]
`,
			wantSubject:  "failures.orders",
			wantAttempts: 1,
		},
		{
			name: "workflow object overrides the default",
			config: `deadLetter:
  subject: failures.orders
  attempts: 2
triggers:
  orders.created:
    command: [run]
    deadLetter:
      subject: failures.review
      attempts: 4
`,
			wantSubject:  "failures.review",
			wantAttempts: 4,
		},
		{
			name: "workflow string overrides the default",
			config: `deadLetter: failures.orders
triggers:
  orders.created:
    command: [run]
    deadLetter: failures.review
`,
			wantSubject:  "failures.review",
			wantAttempts: 1,
		},
		{
			name: "workflow object defaults attempts",
			config: `triggers:
  orders.created:
    command: [run]
    deadLetter:
      subject: failures.review
`,
			wantSubject:  "failures.review",
			wantAttempts: 1,
		},
		{
			name: "workflow disables the default",
			config: `deadLetter: failures.orders
triggers:
  orders.created:
    command: [run]
    deadLetter: null
`,
		},
		{
			name: "no dead letter",
			config: `triggers:
  orders.created:
    command: [run]
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.config)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			deadLetter := set.Configs[0].Triggers["orders.created"].DeadLetter
			if tt.wantSubject == "" {
				if deadLetter != nil {
					t.Errorf("dead letter = %#v, want nil", deadLetter)
				}
				return
			}
			if deadLetter == nil {
				t.Fatal("dead letter = nil, want a resolved dead letter")
			}
			if deadLetter.Subject != tt.wantSubject {
				t.Errorf("dead-letter subject = %q, want %q", deadLetter.Subject, tt.wantSubject)
			}
			if deadLetter.Attempts != tt.wantAttempts {
				t.Errorf("dead-letter attempts = %d, want %d", deadLetter.Attempts, tt.wantAttempts)
			}
		})
	}
}

func TestUnmarshalDeadLetterJSON(t *testing.T) {
	tests := []struct {
		name         string
		data         string
		wantSubject  string
		wantAttempts int
	}{
		{
			name:         "defaults attempts",
			data:         `{"subject":"failures.review"}`,
			wantSubject:  "failures.review",
			wantAttempts: 1,
		},
		{
			name:         "keeps explicit attempts",
			data:         `{"subject":"failures.review","attempts":4}`,
			wantSubject:  "failures.review",
			wantAttempts: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var deadLetter DeadLetter
			if err := json.Unmarshal([]byte(tt.data), &deadLetter); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}
			if deadLetter.Subject != tt.wantSubject || deadLetter.Attempts != tt.wantAttempts {
				t.Errorf("dead letter = %#v, want subject %q with %d attempts", deadLetter, tt.wantSubject, tt.wantAttempts)
			}
		})
	}
}

func TestLoadRejectsInvalidDeadLetters(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantField string
		contains  string
	}{
		{
			name: "top-level subject is required",
			config: `deadLetter:
  attempts: 2
triggers:
  orders.created:
    command: [run]
`,
			wantField: "deadLetter.subject",
			contains:  "required",
		},
		{
			name: "workflow subject is required",
			config: `triggers:
  orders.created:
    command: [run]
    deadLetter:
      attempts: 2
`,
			wantField: "triggers.orders.created.deadLetter.subject",
			contains:  "required",
		},
		{
			name: "top-level attempts below one",
			config: `deadLetter:
  subject: failures.orders
  attempts: 0
triggers:
  orders.created:
    command: [run]
`,
			wantField: "deadLetter.attempts",
			contains:  "1",
		},
		{
			name: "workflow attempts below one",
			config: `triggers:
  orders.created:
    command: [run]
    deadLetter:
      subject: failures.orders
      attempts: -1
`,
			wantField: "triggers.orders.created.deadLetter.attempts",
			contains:  "1",
		},
		{
			name: "top-level wildcard subject",
			config: `deadLetter: failures.*
triggers:
  orders.created:
    command: [run]
`,
			wantField: "deadLetter.subject",
			contains:  "literal",
		},
		{
			name: "workflow wildcard subject",
			config: `triggers:
  orders.created:
    command: [run]
    deadLetter: failures.>
`,
			wantField: "triggers.orders.created.deadLetter.subject",
			contains:  "literal",
		},
		{
			name: "workflow dead letter matches its mapped trigger",
			config: `triggers:
  "orders.*":
    command: [run]
    deadLetter: orders.failed
`,
			wantField: "triggers.orders.*.deadLetter.subject",
			contains:  "orders.*",
		},
		{
			name: "inherited dead letter matches its trigger",
			config: `deadLetter: orders.failed
triggers:
  "orders.*":
    command: [run]
`,
			wantField: "triggers.orders.*.deadLetter.subject",
			contains:  "orders.*",
		},
		{
			name: "workflow dead letter matches an additional trigger",
			config: `triggers:
  orders.created:
    command: [run]
    subjects: [shipped.*]
    deadLetter: shipped.failed
`,
			wantField: "triggers.orders.created.deadLetter.subject",
			contains:  "shipped.*",
		},
		{
			name: "invalid top-level dead letter is rejected when overridden",
			config: `deadLetter:
  subject: failures.orders
  attempts: 0
triggers:
  orders.created:
    command: [run]
    deadLetter: failures.review
`,
			wantField: "deadLetter.attempts",
			contains:  "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.config)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error %q does not contain %q", err, tt.contains)
			}
		})
	}
}
