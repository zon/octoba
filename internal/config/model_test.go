package config

import (
	"strings"
	"testing"
)

func TestLoadResolvesEffectiveModel(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantModel string
	}{
		{
			name: "root model applies",
			config: `model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    command: [run]
`,
			wantModel: "anthropic/claude-sonnet-5-5",
		},
		{
			name: "workflow model overrides the root model",
			config: `model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    command: [run]
    model: openai/gpt-5
`,
			wantModel: "openai/gpt-5",
		},
		{
			name: "workflow model without a root model",
			config: `workflows:
  orders.created:
    command: [run]
    model: openai/gpt-5
`,
			wantModel: "openai/gpt-5",
		},
		{
			name: "no model",
			config: `workflows:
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

			got := set.Configs[0].Workflows["orders.created"].EffectiveModel
			if got != tt.wantModel {
				t.Errorf("effective model = %q, want %q", got, tt.wantModel)
			}
		})
	}
}

func TestLoadRejectsInvalidModel(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantField string
	}{
		{
			name: "root model without a slash",
			config: `model: claude-sonnet-5-5
workflows:
  orders.created:
    command: [run]
`,
			wantField: "model",
		},
		{
			name: "root model with an empty provider",
			config: `model: /claude-sonnet-5-5
workflows:
  orders.created:
    command: [run]
`,
			wantField: "model",
		},
		{
			name: "root model with an empty model",
			config: `model: anthropic/
workflows:
  orders.created:
    command: [run]
`,
			wantField: "model",
		},
		{
			name: "workflow model without a slash",
			config: `workflows:
  orders.created:
    command: [run]
    model: gpt-5
`,
			wantField: "workflows.orders.created.model",
		},
		{
			name: "workflow model with an empty provider",
			config: `workflows:
  orders.created:
    command: [run]
    model: /gpt-5
`,
			wantField: "workflows.orders.created.model",
		},
		{
			name: "workflow model with an empty model",
			config: `workflows:
  orders.created:
    command: [run]
    model: openai/
`,
			wantField: "workflows.orders.created.model",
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
		})
	}
}

func TestLoadRejectsInputMappingInModel(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantField string
	}{
		{
			name: "root model",
			config: `model: "{{subject}}"
workflows:
  orders.created:
    command: [run]
`,
			wantField: "model",
		},
		{
			name: "workflow model",
			config: `workflows:
  orders.created:
    command: [run]
    model: "anthropic/{{body.model}}"
`,
			wantField: "workflows.orders.created.model",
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
			if !strings.Contains(err.Error(), "mapping") {
				t.Errorf("error %q does not mention a mapping", err)
			}
		})
	}
}
