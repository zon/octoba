package config

import (
	"strings"
	"testing"
)

func TestLoadAcceptsInputMapping(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
deadLetter: failures.orders
image: {repository: registry/orders, tag: v1}
triggers:
  orders.created:
    command: [run, "{{subject}}"]
    args: ["--tenant", "{{header.tenant}}", "{{body.order.total}}"]
    out:
      - subject: review.created
        default: "{{body.order.total}}"
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Triggers["orders.created"]
	if len(workflow.Command) != 2 || workflow.Command[1] != "{{subject}}" {
		t.Errorf("workflow command = %v, want the input mapping", workflow.Command)
	}
	if len(workflow.Args) != 3 || workflow.Args[2] != "{{body.order.total}}" {
		t.Errorf("workflow args = %v, want the input mappings", workflow.Args)
	}
	if len(workflow.Out) != 1 || workflow.Out[0].Default != "{{body.order.total}}" {
		t.Errorf("workflow outputs = %#v, want the input mapping default", workflow.Out)
	}
}

func TestLoadAcceptsPromptInputMapping(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    prompt: "Review order {{body.order.id}} for {{header.tenant}} from {{subject}}"
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Triggers["orders.created"]
	want := "Review order {{body.order.id}} for {{header.tenant}} from {{subject}}"
	if workflow.Prompt != want {
		t.Errorf("workflow prompt = %q, want %q", workflow.Prompt, want)
	}
}

func TestLoadAcceptsInputMappingWithWhitespace(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run, "{{ subject }}"]
    args: ["{{ body.order.id }}"]
    out:
      - subject: review.created
        default: "{{ header.tenant }}"
`)

	if _, err := Load(root); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadRejectsInputMappingOutsideAllowedFields(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantField string
	}{
		{
			name: "context",
			config: `context: "kind-{{subject}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "context",
		},
		{
			name: "workflow name",
			config: `triggers:
  orders.created:
    command: [run]
    name: "{{subject}}"
`,
			wantField: "triggers.orders.created.name",
		},
		{
			name: "mapped subject pattern",
			config: `triggers:
  "{{subject}}":
    command: [run]
`,
			wantField: "triggers.{{subject}}",
		},
		{
			name: "workflow subjects",
			config: `triggers:
  orders.created:
    command: [run]
    subjects: ["orders.{{body.x}}"]
`,
			wantField: "triggers.orders.created.subjects[0]",
		},
		{
			name: "top-level image repository",
			config: `image: {repository: "{{body.x}}"}
triggers:
  orders.created:
    command: [run]
`,
			wantField: "image.repository",
		},
		{
			name: "top-level image tag",
			config: `image: {repository: registry/orders, tag: "{{header.x}}"}
triggers:
  orders.created:
    command: [run]
`,
			wantField: "image.tag",
		},
		{
			name: "workflow image repository",
			config: `triggers:
  orders.created:
    command: [run]
    image: {repository: "{{body.x}}"}
`,
			wantField: "triggers.orders.created.image.repository",
		},
		{
			name: "workflow image tag",
			config: `triggers:
  orders.created:
    command: [run]
    image: {repository: registry/orders, tag: "{{header.x}}"}
`,
			wantField: "triggers.orders.created.image.tag",
		},
		{
			name: "top-level dead letter string",
			config: `deadLetter: "{{subject}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "deadLetter.subject",
		},
		{
			name: "top-level dead letter object",
			config: `deadLetter:
  subject: "{{body.x}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "deadLetter.subject",
		},
		{
			name: "workflow dead letter string",
			config: `triggers:
  orders.created:
    command: [run]
    deadLetter: "{{subject}}"
`,
			wantField: "triggers.orders.created.deadLetter.subject",
		},
		{
			name: "workflow mutex",
			config: `triggers:
  orders.created:
    command: [run]
    mutex: "{{subject}}"
`,
			wantField: "triggers.orders.created.mutex",
		},
		{
			name: "repo uri",
			config: `repos:
  - uri: "github.com/zon/{{subject}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "repos[0].uri",
		},
		{
			name: "repo dir",
			config: `repos:
  - uri: github.com/zon/octoba
    dir: "{{body.repo}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "repos[0].dir",
		},
		{
			name: "second repo uri",
			config: `repos:
  - uri: github.com/zon/octoba
  - uri: "github.com/zon/{{header.repo}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "repos[1].uri",
		},
		{
			name: "output string",
			config: `triggers:
  orders.created:
    command: [run]
    out: ["review.{{subject}}"]
`,
			wantField: "triggers.orders.created.out[0]",
		},
		{
			name: "output subject",
			config: `triggers:
  orders.created:
    command: [run]
    out:
      - subject: "review.{{subject}}"
`,
			wantField: "triggers.orders.created.out[0].subject",
		},
		{
			name: "output environment variable",
			config: `triggers:
  orders.created:
    command: [run]
    out:
      - subject: review.created
        env: "OUTPUT_{{subject}}"
`,
			wantField: "triggers.orders.created.out[0].env",
		},
		{
			name: "output file path",
			config: `triggers:
  orders.created:
    command: [run]
    out:
      - subject: review.created
        file: "{{body.x}}.json"
`,
			wantField: "triggers.orders.created.out[0].file",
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

func TestLoadRejectsInvalidInputMapping(t *testing.T) {
	tests := []struct {
		name      string
		workflow  string
		wantField string
	}{
		{
			name:      "command",
			workflow:  "    command: [run, \"{{unknown}}\"]\n",
			wantField: "triggers.orders.created.command[1]",
		},
		{
			name:      "args",
			workflow:  "    command: [run]\n    args: [\"{{header.}}\"]\n",
			wantField: "triggers.orders.created.args[0]",
		},
		{
			name:      "prompt",
			workflow:  "    prompt: \"{{unknown}}\"\n",
			wantField: "triggers.orders.created.prompt",
		},
		{
			name:      "output default",
			workflow:  "    command: [run]\n    out:\n      - subject: review.created\n        default: \"{{body.}}\"\n",
			wantField: "triggers.orders.created.out[0].default",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n"+tt.workflow)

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
