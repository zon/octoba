package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoadAcceptsWebhooks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
webhooks:
  github.zon/octoba.pr-comment:
    events: [Issue_Comment, issue_comment]
    filters:
      require:
        - path: sender.login
          values: [zon]
      reject:
        - path: sender.login
          values: ["dependabot[bot]"]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(set.Configs) != 1 {
		t.Fatalf("configs = %d, want 1", len(set.Configs))
	}

	webhook := set.Configs[0].Webhooks["github.zon/octoba.pr-comment"]
	if webhook == nil {
		t.Fatal("webhook = nil, want the mapped webhook")
	}
	if want := []string{"issue_comment"}; !reflect.DeepEqual(webhook.Events, want) {
		t.Errorf("events = %v, want %v", webhook.Events, want)
	}
	wantFilters := Filters{
		Require: []Filter{{Path: "sender.login", Values: []string{"zon"}}},
		Reject:  []Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
	}
	if !reflect.DeepEqual(webhook.Filters, wantFilters) {
		t.Errorf("filters = %#v, want %#v", webhook.Filters, wantFilters)
	}
}

func TestLoadAcceptsWebhookOnlyConfig(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
webhooks:
  github.zon/octoba.push: {}
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(set.Configs[0].Webhooks) != 1 {
		t.Errorf("webhooks = %d, want 1", len(set.Configs[0].Webhooks))
	}
}

func TestLoadAcceptsEmptyWebhookFields(t *testing.T) {
	tests := []struct {
		name      string
		webhook   string
		wantEmpty bool
	}{
		{name: "empty webhook", webhook: "  github.zon/octoba.push: {}\n", wantEmpty: true},
		{name: "null webhook", webhook: "  github.zon/octoba.push:\n", wantEmpty: true},
		{
			name: "empty events",
			webhook: `  github.zon/octoba.push:
    events: []
`,
			wantEmpty: true,
		},
		{
			name: "empty filters object",
			webhook: `  github.zon/octoba.push:
    filters: {}
`,
			wantEmpty: true,
		},
		{
			name: "empty filter lists",
			webhook: `  github.zon/octoba.push:
    filters:
      require: []
      reject: []
`,
			wantEmpty: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nwebhooks:\n"+tt.webhook)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			webhook := set.Configs[0].Webhooks["github.zon/octoba.push"]
			if webhook == nil {
				t.Fatal("webhook = nil, want the mapped webhook")
			}
			if len(webhook.Events) != 0 {
				t.Errorf("events = %v, want none", webhook.Events)
			}
			if len(webhook.Filters.Require) != 0 || len(webhook.Filters.Reject) != 0 {
				t.Errorf("filters = %#v, want none", webhook.Filters)
			}
		})
	}
}

func TestLoadRejectsInvalidWebhooks(t *testing.T) {
	tests := []struct {
		name      string
		webhook   string
		wantField string
		contains  []string
	}{
		{
			name: "wildcard subject star",
			webhook: `  github.zon/octoba.*: {}
`,
			wantField: "webhooks.github.zon/octoba.*",
			contains:  []string{"wildcard"},
		},
		{
			name: "wildcard subject greater-than",
			webhook: `  github.zon/octoba.>: {}
`,
			wantField: "webhooks.github.zon/octoba.>",
			contains:  []string{"wildcard"},
		},
		{
			name: "empty subject token",
			webhook: `  github..push: {}
`,
			wantField: "webhooks.github..push",
			contains:  []string{"empty token"},
		},
		{
			name: "event with dot",
			webhook: `  github.zon/octoba.push:
    events: [pull_request.opened]
`,
			wantField: "webhooks.github.zon/octoba.push.events[0]",
			contains:  []string{"pull_request.opened"},
		},
		{
			name: "event with star",
			webhook: `  github.zon/octoba.push:
    events: ["*"]
`,
			wantField: "webhooks.github.zon/octoba.push.events[0]",
			contains:  []string{"wildcard"},
		},
		{
			name: "event with greater-than",
			webhook: `  github.zon/octoba.push:
    events: [">"]
`,
			wantField: "webhooks.github.zon/octoba.push.events[0]",
			contains:  []string{"greater-than"},
		},
		{
			name: "event with whitespace",
			webhook: `  github.zon/octoba.push:
    events: ["pull request"]
`,
			wantField: "webhooks.github.zon/octoba.push.events[0]",
			contains:  []string{"whitespace"},
		},
		{
			name: "empty event",
			webhook: `  github.zon/octoba.push:
    events: [""]
`,
			wantField: "webhooks.github.zon/octoba.push.events[0]",
			contains:  []string{"empty"},
		},
		{
			name: "missing filter path",
			webhook: `  github.zon/octoba.push:
    filters:
      require:
        - values: [refs/heads/main]
`,
			wantField: "webhooks.github.zon/octoba.push.filters.require[0].path",
			contains:  []string{"required"},
		},
		{
			name: "empty filter path segment",
			webhook: `  github.zon/octoba.push:
    filters:
      require:
        - path: sender..login
          values: [zon]
`,
			wantField: "webhooks.github.zon/octoba.push.filters.require[0].path",
			contains:  []string{"empty segment"},
		},
		{
			name: "empty filter values",
			webhook: `  github.zon/octoba.push:
    filters:
      reject:
        - path: sender.login
          values: []
`,
			wantField: "webhooks.github.zon/octoba.push.filters.reject[0].values",
			contains:  []string{"required"},
		},
		{
			name: "empty filter value string",
			webhook: `  github.zon/octoba.push:
    filters:
      reject:
        - path: sender.login
          values: [bot, ""]
`,
			wantField: "webhooks.github.zon/octoba.push.filters.reject[0].values[1]",
			contains:  []string{"empty"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nwebhooks:\n"+tt.webhook)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			for _, part := range tt.contains {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not contain %q", err, part)
				}
			}
		})
	}
}

func TestLoadRequiresSourceWhenWebhooksAreEmpty(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nwebhooks: {}\n")

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	for _, part := range []string{"trigger", "schedule", "webhook"} {
		if !strings.Contains(configErr.Message, part) {
			t.Errorf("error = %q, want it to name %q", err, part)
		}
	}
}
