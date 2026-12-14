package config

import (
	"strings"
	"testing"
)

func TestLoadAcceptsInputAndOutputSchemaReferences(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order: {type: object}
  invoice: {type: object}
triggers:
  orders.created:
    command: [run]
    input:
      schema: order
    out:
      - subject: review.created
        schema: invoice
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Triggers["orders.created"]
	if workflow.Input == nil {
		t.Fatal("workflow input = nil, want the order schema reference")
	}
	if workflow.Input.Schema != "order" {
		t.Errorf("workflow input schema = %q, want %q", workflow.Input.Schema, "order")
	}
	if got := workflow.Out[0].Schema; got != "invoice" {
		t.Errorf("output schema = %q, want %q", got, "invoice")
	}
}

func TestLoadAcceptsScheduleOutputSchemaReference(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  invoice: {type: object}
schedule:
  "@hourly":
    command: [run]
    out:
      - subject: review.created
        schema: invoice
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := set.Configs[0].Schedule["@hourly"].Out[0].Schema; got != "invoice" {
		t.Errorf("output schema = %q, want %q", got, "invoice")
	}
}

func TestLoadRejectsMissingSchemaReference(t *testing.T) {
	tests := []struct {
		name      string
		workflow  string
		wantField string
	}{
		{
			name: "trigger input",
			workflow: `triggers:
  orders.created:
    command: [run]
    input:
      schema: absent
`,
			wantField: "triggers.orders.created.input.schema",
		},
		{
			name: "trigger output",
			workflow: `triggers:
  orders.created:
    command: [run]
    out:
      - subject: review.created
        schema: absent
`,
			wantField: "triggers.orders.created.out[0].schema",
		},
		{
			name: "schedule output",
			workflow: `schedule:
  "@hourly":
    command: [run]
    out:
      - subject: review.created
        schema: absent
`,
			wantField: "schedule.@hourly.out[0].schema",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschemas:\n  order: {type: object}\n"+tt.workflow)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			for _, part := range []string{"absent", "schema"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestLoadRejectsScheduleInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "schema", input: "    input:\n      schema: order\n"},
		{name: "empty object", input: "    input: {}\n"},
		{name: "null", input: "    input: null\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order: {type: object}
schedule:
  "@hourly":
    command: [run]
`+tt.input)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "schedule.@hourly.input" {
				t.Errorf("error field = %q, want %q", configErr.Field, "schedule.@hourly.input")
			}
			if !strings.Contains(err.Error(), "input") {
				t.Errorf("error = %q, want it to name input", err)
			}
		})
	}
}

func TestLoadRejectsInputMappingInSchemaReferences(t *testing.T) {
	tests := []struct {
		name      string
		workflow  string
		wantField string
	}{
		{
			name: "trigger input schema",
			workflow: `triggers:
  orders.created:
    command: [run]
    input:
      schema: "{{body.schema}}"
`,
			wantField: "triggers.orders.created.input.schema",
		},
		{
			name: "trigger output schema",
			workflow: `triggers:
  orders.created:
    command: [run]
    out:
      - subject: review.created
        schema: "{{body.schema}}"
`,
			wantField: "triggers.orders.created.out[0].schema",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.workflow)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), "mapping") {
				t.Errorf("error = %q, want it to mention a mapping", err)
			}
		})
	}
}
