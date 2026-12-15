package config

import (
	"strings"
	"testing"
)

func TestLoadDerivesOutputNames(t *testing.T) {
	tests := []struct {
		name     string
		subject  string
		wantEnv  string
		wantFile string
	}{
		{
			name:     "dotted subject",
			subject:  "review.created",
			wantEnv:  "OUTPUT_REVIEW_CREATED",
			wantFile: "/outputs/review-created.json",
		},
		{
			name:     "mixed separators and case",
			subject:  "Orders.Created-Now",
			wantEnv:  "OUTPUT_ORDERS_CREATED_NOW",
			wantFile: "/outputs/orders-created-now.json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out: [`+tt.subject+`]
`)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			output := set.Configs[0].Triggers["orders.created"].Out[0]
			if output.Env != tt.wantEnv {
				t.Errorf("output env = %q, want %q", output.Env, tt.wantEnv)
			}
			if output.File != tt.wantFile {
				t.Errorf("output file = %q, want %q", output.File, tt.wantFile)
			}
		})
	}
}

func TestLoadOutputObjectOverridesNames(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out:
      - subject: review.created
        env: REVIEW_PATH
        file: review.json
        default: "{{body.review}}"
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	output := set.Configs[0].Triggers["orders.created"].Out[0]
	if output.Env != "REVIEW_PATH" {
		t.Errorf("output env = %q, want %q", output.Env, "REVIEW_PATH")
	}
	if output.File != "review.json" {
		t.Errorf("output file = %q, want %q", output.File, "review.json")
	}
	if output.Default != "{{body.review}}" {
		t.Errorf("output default = %q, want %q", output.Default, "{{body.review}}")
	}
}

func TestLoadRejectsOutputWithoutSubject(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		wantField string
	}{
		{
			name:      "empty string",
			output:    `      - ""`,
			wantField: "triggers.orders.created.out[0]",
		},
		{
			name:      "object without subject",
			output:    "      - env: REVIEW_PATH",
			wantField: "triggers.orders.created.out[0].subject",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out:
`+tt.output+"\n")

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

func TestLoadRejectsInvalidOutputSubject(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		wantField string
	}{
		{
			name:      "single token wildcard",
			output:    `      - review.*`,
			wantField: "triggers.orders.created.out[0]",
		},
		{
			name:      "rest wildcard",
			output:    `      - review.>`,
			wantField: "triggers.orders.created.out[0]",
		},
		{
			name:      "partial wildcard",
			output:    `      - subject: review*`,
			wantField: "triggers.orders.created.out[0].subject",
		},
		{
			name:      "empty token",
			output:    `      - review..x`,
			wantField: "triggers.orders.created.out[0]",
		},
		{
			name:      "whitespace",
			output:    `      - subject: review x`,
			wantField: "triggers.orders.created.out[0].subject",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out:
`+tt.output+"\n")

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

func TestLoadRejectsDuplicateOutputs(t *testing.T) {
	tests := []struct {
		name       string
		outputs    string
		wantField  string
		wantValues []string
	}{
		{
			name: "derived environment variable",
			outputs: `      - review.created
      - review_created
`,
			wantField:  "triggers.orders.created.out[1].env",
			wantValues: []string{"review.created", "review_created"},
		},
		{
			name: "overridden environment variable",
			outputs: `      - subject: review.created
      - subject: order.created
        env: OUTPUT_REVIEW_CREATED
`,
			wantField:  "triggers.orders.created.out[1].env",
			wantValues: []string{"review.created", "order.created"},
		},
		{
			name: "derived file path",
			outputs: `      - subject: review.created
        env: REVIEW_A
      - subject: REVIEW.CREATED
        env: REVIEW_B
`,
			wantField:  "triggers.orders.created.out[1].file",
			wantValues: []string{"review.created", "REVIEW.CREATED"},
		},
		{
			name: "overridden file path",
			outputs: `      - subject: review.created
      - subject: order.created
        file: /outputs/review-created.json
`,
			wantField:  "triggers.orders.created.out[1].file",
			wantValues: []string{"review.created", "order.created"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out:
`+tt.outputs)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			for _, value := range tt.wantValues {
				if !strings.Contains(err.Error(), value) {
					t.Errorf("error %q does not name output %q", err, value)
				}
			}
		})
	}
}

func TestLoadAcceptsFanoutOutputWithArraySchema(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  orders:
    type: array
    items: {type: object}
triggers:
  orders.created:
    command: [run]
    out:
      - subject: orders.item
        schema: orders
        fanout: true
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	output := set.Configs[0].Triggers["orders.created"].Out[0]
	if !output.Fanout {
		t.Error("output fanout = false, want true")
	}
}

func TestLoadRejectsFanoutOutputWithConflictingSchema(t *testing.T) {
	tests := []struct {
		name   string
		schema string
	}{
		{name: "object", schema: "    type: object\n"},
		{name: "type list without array", schema: "    type: [object, string]\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order:
`+tt.schema+`triggers:
  orders.created:
    command: [run]
    out:
      - subject: orders.item
        schema: order
        fanout: true
`)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "triggers.orders.created.out[0].schema" {
				t.Errorf("error field = %q, want %q", configErr.Field, "triggers.orders.created.out[0].schema")
			}
			for _, part := range []string{"order", "fanout", "array"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestLoadRejectsOutputMatchingWorkflowTrigger(t *testing.T) {
	tests := []struct {
		name      string
		subjects  string
		output    string
		wantField string
		contains  string
	}{
		{
			name:      "mapped trigger",
			output:    "      - subject: orders.created\n",
			wantField: "triggers.orders.created.out[0].subject",
			contains:  "orders.created",
		},
		{
			name:      "additional wildcard trigger",
			subjects:  "    subjects: [shipped.*]\n",
			output:    "      - shipped.created\n",
			wantField: "triggers.orders.created.out[0]",
			contains:  "shipped.*",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
`+tt.subjects+`    out:
`+tt.output)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error %q does not name trigger %q", err, tt.contains)
			}
		})
	}
}

func TestLoadValidatesAllOutputsTogether(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out:
      - review.created
      - subject: ""
      - shipment.created
`)

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	if configErr.File != ".octoba/config.yaml" {
		t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
	}
	if configErr.Field != "triggers.orders.created.out[1].subject" {
		t.Errorf("error field = %q, want %q", configErr.Field, "triggers.orders.created.out[1].subject")
	}
}

func TestLoadAcceptsOutputOutsideWorkflowTriggers(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    out: [review.created]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := set.Configs[0].Triggers["orders.created"].Out[0].Subject; got != "review.created" {
		t.Errorf("output subject = %q, want %q", got, "review.created")
	}
}
