package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLoadRequiresWorkflowCommand(t *testing.T) {
	tests := []struct {
		name     string
		workflow string
		wantErr  bool
	}{
		{name: "missing command", workflow: "", wantErr: true},
		{name: "empty command list", workflow: "    command: []\n", wantErr: true},
		{name: "empty command value", workflow: "    command: [\"\"]\n", wantErr: true},
		{name: "command", workflow: "    command: [run]\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n"+tt.workflow)

			_, err := Load(root)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				return
			}

			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if configErr.Field != "triggers.orders.created.command" {
				t.Errorf("error field = %q, want %q", configErr.Field, "triggers.orders.created.command")
			}
		})
	}
}

func TestLoadValidatesWorkflowPrompt(t *testing.T) {
	tests := []struct {
		name       string
		workflow   string
		wantErr    bool
		wantField  string
		wantPrompt string
	}{
		{name: "missing command and prompt", wantErr: true, wantField: "triggers.orders.created.command"},
		{name: "empty prompt", workflow: "    prompt: \"\"\n", wantErr: true, wantField: "triggers.orders.created.prompt"},
		{name: "whitespace prompt", workflow: "    prompt: \"  \"\n", wantErr: true, wantField: "triggers.orders.created.prompt"},
		{name: "prompt with args", workflow: "    prompt: review the order\n    args: [--flag]\n", wantErr: true, wantField: "triggers.orders.created.args"},
		{name: "command and prompt", workflow: "    command: [run]\n    prompt: review the order\n", wantErr: true, wantField: "triggers.orders.created.prompt"},
		{name: "prompt", workflow: "    prompt: review the order\n", wantPrompt: "review the order"},
		{name: "command with args", workflow: "    command: [run]\n    args: [--flag]\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n"+tt.workflow)

			set, err := Load(root)
			if tt.wantErr {
				configErr := requireConfigError(t, err)
				if configErr.File != ".octoba/config.yaml" {
					t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
				}
				if configErr.Field != tt.wantField {
					t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			workflow := set.Configs[0].Triggers["orders.created"]
			if workflow.Prompt != tt.wantPrompt {
				t.Errorf("workflow prompt = %q, want %q", workflow.Prompt, tt.wantPrompt)
			}
		})
	}
}

func TestLoadResolvesWorkflowImage(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantRepo  string
		wantField string
		wantError bool
	}{
		{
			name:     "top-level image is the default",
			config:   "image: {repository: registry/orders, tag: v1}\ntriggers:\n  orders.created:\n    command: [run]\n",
			wantRepo: "registry/orders",
		},
		{
			name:     "workflow image overrides the default",
			config:   "image: {repository: registry/orders, tag: v1}\ntriggers:\n  orders.created:\n    command: [run]\n    image: {repository: registry/review, tag: v2}\n",
			wantRepo: "registry/review",
		},
		{
			name:   "no image",
			config: "triggers:\n  orders.created:\n    command: [run]\n",
		},
		{
			name:      "top-level image without repository",
			config:    "image: {tag: v1}\ntriggers:\n  orders.created:\n    command: [run]\n",
			wantError: true,
			wantField: "image.repository",
		},
		{
			name:      "workflow image without repository",
			config:    "image: {repository: registry/orders}\ntriggers:\n  orders.created:\n    command: [run]\n    image: {tag: v2}\n",
			wantError: true,
			wantField: "triggers.orders.created.image.repository",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.config)

			set, err := Load(root)
			if tt.wantError {
				configErr := requireConfigError(t, err)
				if configErr.File != ".octoba/config.yaml" {
					t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
				}
				if configErr.Field != tt.wantField {
					t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			image := set.Configs[0].Triggers["orders.created"].Image
			if tt.wantRepo == "" {
				if image != nil {
					t.Errorf("workflow image = %#v, want nil", image)
				}
				return
			}
			if image == nil {
				t.Fatal("workflow image = nil, want a resolved image")
			}
			if image.Repository != tt.wantRepo {
				t.Errorf("workflow image repository = %q, want %q", image.Repository, tt.wantRepo)
			}
		})
	}
}

func TestLoadResolvesWorkflowTTL(t *testing.T) {
	tests := []struct {
		name       string
		ttl        string
		clusterTTL time.Duration
		want       time.Duration
		wantError  bool
	}{
		{name: "workflow ttl overrides the cluster ttl", ttl: "ttl: 24h\n", clusterTTL: 48 * time.Hour, want: 24 * time.Hour},
		{name: "defaults to the cluster ttl", clusterTTL: 48 * time.Hour, want: 48 * time.Hour},
		{name: "defaults to the default cluster ttl", want: DefaultWorkflowTTL},
		{name: "invalid duration", ttl: "ttl: soon\n", wantError: true},
		{name: "zero duration", ttl: "ttl: 0s\n", wantError: true},
		{name: "negative duration", ttl: "ttl: -1h\n", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			workflow := "    command: [run]\n"
			if tt.ttl != "" {
				workflow += "    " + tt.ttl
			}
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n"+workflow)

			var options []LoadOption
			if tt.clusterTTL != 0 {
				options = append(options, WithWorkflowTTL(tt.clusterTTL))
			}
			set, err := Load(root, options...)
			if tt.wantError {
				configErr := requireConfigError(t, err)
				if configErr.File != ".octoba/config.yaml" {
					t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
				}
				if configErr.Field != "triggers.orders.created.ttl" {
					t.Errorf("error field = %q, want %q", configErr.Field, "triggers.orders.created.ttl")
				}
				if !strings.Contains(err.Error(), "duration") {
					t.Errorf("error %q does not mention a duration", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got := set.Configs[0].Triggers["orders.created"].EffectiveTTL; got != tt.want {
				t.Errorf("effective ttl = %v, want %v", got, tt.want)
			}
		})
	}
}

func requireConfigError(t *testing.T, err error) *Error {
	t.Helper()

	if err == nil {
		t.Fatal("Load() error = nil, want an error")
	}
	var configErr *Error
	if !errors.As(err, &configErr) {
		t.Fatalf("Load() error = %T %v, want *Error", err, err)
	}
	return configErr
}
