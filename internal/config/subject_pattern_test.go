package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadAddsMappedSubjectPattern(t *testing.T) {
	tests := []struct {
		name     string
		subjects string
		want     []string
	}{
		{name: "mapped pattern only", want: []string{"orders.created"}},
		{
			name:     "mapped pattern already listed",
			subjects: "    subjects: [orders.created, orders.shipped]\n",
			want:     []string{"orders.created", "orders.shipped"},
		},
		{
			name:     "additional pattern",
			subjects: "    subjects: [orders.shipped]\n",
			want:     []string{"orders.shipped", "orders.created"},
		},
		{
			name:     "repeats removed",
			subjects: "    subjects: [orders.shipped, orders.shipped]\n",
			want:     []string{"orders.shipped", "orders.created"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n"+tt.subjects)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			got := set.Configs[0].Workflows["orders.created"].Subjects
			if !slices.Equal(got, tt.want) {
				t.Errorf("workflow subjects = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadSharesSubjectPatternAcrossWorkflows(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeFile(t, root, ".octoba/billing.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	for _, config := range set.Configs {
		got := config.Workflows["orders.created"].Subjects
		if !slices.Equal(got, []string{"orders.created"}) {
			t.Errorf("%s workflow subjects = %v, want %v", config.File, got, []string{"orders.created"})
		}
	}
}

func TestLoadRejectsInvalidSubjectPatterns(t *testing.T) {
	tests := []struct {
		name      string
		pattern   string
		subjects  string
		wantField string
		contains  string
	}{
		{
			name:      "empty token in mapped pattern",
			pattern:   "orders..created",
			wantField: "workflows.orders..created",
			contains:  "empty token",
		},
		{
			name:      "rest wildcard before the end in mapped pattern",
			pattern:   "orders.>.created",
			wantField: "workflows.orders.>.created",
			contains:  "before the end",
		},
		{
			name:      "empty subject",
			pattern:   "orders.created",
			subjects:  "    subjects: [\"\"]\n",
			wantField: "workflows.orders.created.subjects[0]",
			contains:  "empty",
		},
		{
			name:      "rest wildcard before the end in subjects",
			pattern:   "orders.created",
			subjects:  "    subjects: [orders.>.created]\n",
			wantField: "workflows.orders.created.subjects[0]",
			contains:  "before the end",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  "+tt.pattern+":\n    command: [run]\n"+tt.subjects)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/orders.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/orders.yaml")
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
