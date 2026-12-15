package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLoadAcceptsSchedule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
image: {repository: registry/orders, tag: v1}
model: anthropic/claude-sonnet-5-5
deadLetter: failures.schedule
secrets: [shared]
repos:
  - github.com/zon/octoba
schedule:
  "0 9 * * 1-5":
    prompt: Summarize yesterday's orders
    out: [review.created]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Schedule["0 9 * * 1-5"]
	if workflow == nil {
		t.Fatal("schedule workflow = nil")
	}
	if workflow.Prompt != "Summarize yesterday's orders" {
		t.Errorf("prompt = %q, want %q", workflow.Prompt, "Summarize yesterday's orders")
	}
	if len(workflow.Subjects) != 0 {
		t.Errorf("schedule subjects = %v, want none", workflow.Subjects)
	}
	if len(workflow.Repos) != 1 || workflow.Repos[0].URI != "github.com/zon/octoba" {
		t.Errorf("schedule repos = %#v, want the top-level repos", workflow.Repos)
	}
	if workflow.Image == nil || workflow.Image.Repository != "registry/orders" {
		t.Errorf("schedule image = %#v, want the top-level image", workflow.Image)
	}
	if workflow.EffectiveModel != "anthropic/claude-sonnet-5-5" {
		t.Errorf("effective model = %q, want the top-level model", workflow.EffectiveModel)
	}
	if workflow.DeadLetter == nil || workflow.DeadLetter.Subject != "failures.schedule" {
		t.Errorf("schedule dead letter = %#v, want the top-level dead letter", workflow.DeadLetter)
	}
	if len(workflow.Secrets) != 1 || workflow.Secrets[0].Name != "shared" {
		t.Errorf("schedule secrets = %#v, want the top-level Secret", workflow.Secrets)
	}
	if len(workflow.Out) != 1 || workflow.Out[0].Subject != "review.created" {
		t.Errorf("schedule outputs = %#v, want the configured output", workflow.Out)
	}
}

func TestLoadResolvesScheduleOverrides(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
image: {repository: registry/orders}
model: anthropic/claude-sonnet-5-5
deadLetter: failures.default
secrets: [shared]
schedule:
  "@hourly":
    command: [run]
    image: {repository: registry/review}
    model: openai/gpt-5
    deadLetter: failures.hourly
    ttl: 24h
    mutex: orders
    secrets:
      - name: shared
        destFile: /run/secrets/shared
      - name: extra
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	workflow := set.Configs[0].Schedule["@hourly"]
	if workflow.Image == nil || workflow.Image.Repository != "registry/review" {
		t.Errorf("schedule image = %#v, want the schedule image", workflow.Image)
	}
	if workflow.EffectiveModel != "openai/gpt-5" {
		t.Errorf("effective model = %q, want the schedule model", workflow.EffectiveModel)
	}
	if workflow.DeadLetter == nil || workflow.DeadLetter.Subject != "failures.hourly" {
		t.Errorf("schedule dead letter = %#v, want the schedule dead letter", workflow.DeadLetter)
	}
	if workflow.EffectiveTTL != 24*time.Hour {
		t.Errorf("effective ttl = %v, want 24h", workflow.EffectiveTTL)
	}
	if workflow.Mutex == nil || *workflow.Mutex != "orders" {
		t.Errorf("schedule mutex = %#v, want orders", workflow.Mutex)
	}
	if len(workflow.Secrets) != 2 {
		t.Fatalf("schedule secrets = %#v, want the top-level and schedule Secrets", workflow.Secrets)
	}
	if workflow.Secrets[0].Name != "shared" || workflow.Secrets[0].DestFile != "/run/secrets/shared" {
		t.Errorf("schedule Secret override = %#v, want the schedule mount", workflow.Secrets[0])
	}
	if workflow.Secrets[1].Name != "extra" {
		t.Errorf("schedule Secret = %#v, want extra", workflow.Secrets[1])
	}
}

func TestLoadAcceptsScheduleCronExpressions(t *testing.T) {
	expressions := []string{
		"0 9 * * 1-5",
		"@hourly",
		"@daily",
		"@every 15m",
	}

	for _, expression := range expressions {
		t.Run(expression, func(t *testing.T) {
			root := t.TempDir()
			config := fmt.Sprintf("namespace: shop\nschedule:\n  %q:\n    command: [run]\n", expression)
			writeFile(t, root, ".octoba/config.yaml", config)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if set.Configs[0].Schedule[expression] == nil {
				t.Errorf("schedule %q was not loaded", expression)
			}
		})
	}
}

func TestLoadRejectsInvalidScheduleCron(t *testing.T) {
	tests := []struct {
		name string
		cron string
	}{
		{name: "empty", cron: ""},
		{name: "whitespace", cron: " "},
		{name: "not a cron expression", cron: "not a cron"},
		{name: "too many fields", cron: "0 0 9 * * *"},
		{name: "unknown descriptor", cron: "@sometimes"},
		{name: "timezone prefix", cron: "TZ=America/New_York 0 9 * * *"},
		{name: "cron timezone prefix", cron: "CRON_TZ=America/New_York 0 9 * * *"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			config := fmt.Sprintf("namespace: shop\nschedule:\n  %q:\n    command: [run]\n", tt.cron)
			writeFile(t, root, ".octoba/config.yaml", config)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if want := "schedule." + tt.cron; configErr.Field != want {
				t.Errorf("error field = %q, want %q", configErr.Field, want)
			}
			if !strings.Contains(err.Error(), "cron") {
				t.Errorf("error %q does not mention a cron expression", err)
			}
		})
	}
}

func TestLoadRejectsScheduleSubjects(t *testing.T) {
	tests := []struct {
		name     string
		subjects string
	}{
		{name: "subjects", subjects: "subjects: [orders.created]"},
		{name: "empty subjects", subjects: "subjects: []"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schedule:
  "@hourly":
    command: [run]
    `+tt.subjects+"\n")

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "schedule.@hourly.subjects" {
				t.Errorf("error field = %q, want %q", configErr.Field, "schedule.@hourly.subjects")
			}
			if !strings.Contains(err.Error(), "subjects") {
				t.Errorf("error %q does not name subjects", err)
			}
		})
	}
}

func TestLoadRejectsScheduleInputMapping(t *testing.T) {
	tests := []struct {
		name      string
		workflow  string
		wantField string
	}{
		{
			name:      "prompt",
			workflow:  "    prompt: \"Review {{body.order.id}}\"\n",
			wantField: "schedule.@hourly.prompt",
		},
		{
			name:      "command",
			workflow:  "    command: [run, \"{{subject}}\"]\n",
			wantField: "schedule.@hourly.command[1]",
		},
		{
			name:      "args",
			workflow:  "    command: [run]\n    args: [\"{{header.tenant}}\"]\n",
			wantField: "schedule.@hourly.args[0]",
		},
		{
			name: "output default",
			workflow: `    command: [run]
    out:
      - subject: review.created
        default: "{{body.order.total}}"
`,
			wantField: "schedule.@hourly.out[0].default",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschedule:\n  \"@hourly\":\n"+tt.workflow)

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

func TestLoadValidatesScheduleWorkflow(t *testing.T) {
	tests := []struct {
		name      string
		workflow  string
		wantField string
		contains  string
	}{
		{
			name:      "missing command and prompt",
			wantField: "schedule.@hourly.command",
			contains:  "required",
		},
		{
			name:      "command and prompt",
			workflow:  "    command: [run]\n    prompt: review\n",
			wantField: "schedule.@hourly.prompt",
			contains:  "mutually exclusive",
		},
		{
			name:      "empty prompt",
			workflow:  "    prompt: \"\"\n",
			wantField: "schedule.@hourly.prompt",
			contains:  "required",
		},
		{
			name:      "prompt with args",
			workflow:  "    prompt: review\n    args: [--flag]\n",
			wantField: "schedule.@hourly.args",
			contains:  "prompt",
		},
		{
			name:      "invalid model",
			workflow:  "    command: [run]\n    model: gpt-5\n",
			wantField: "schedule.@hourly.model",
			contains:  "provider",
		},
		{
			name:      "invalid ttl",
			workflow:  "    command: [run]\n    ttl: soon\n",
			wantField: "schedule.@hourly.ttl",
			contains:  "duration",
		},
		{
			name:      "invalid mutex",
			workflow:  "    command: [run]\n    mutex: \"Not A Label\"\n",
			wantField: "schedule.@hourly.mutex",
			contains:  "mutex",
		},
		{
			name:      "image without repository",
			workflow:  "    command: [run]\n    image: {tag: v1}\n",
			wantField: "schedule.@hourly.image.repository",
			contains:  "required",
		},
		{
			name: "output without subject",
			workflow: `    command: [run]
    out:
      - env: REVIEW_PATH
`,
			wantField: "schedule.@hourly.out[0].subject",
			contains:  "required",
		},
		{
			name:      "invalid dead letter",
			workflow:  "    command: [run]\n    deadLetter: {subject: failures.schedule, attempts: 0}\n",
			wantField: "schedule.@hourly.deadLetter.attempts",
			contains:  "1 or more",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschedule:\n  \"@hourly\":\n"+tt.workflow)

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

func TestLoadAcceptsScheduleOutputsOutsideTriggerPatterns(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  "orders.*":
    command: [run]
schedule:
  "@hourly":
    command: [run]
    out: [orders.created]
    deadLetter: orders.failed
`)

	if _, err := Load(root); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadAcceptsSchedulesAtTheSameTime(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schedule:
  "@hourly":
    command: [run]
  "0 * * * *":
    command: [sync]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(set.Configs[0].Schedule) != 2 {
		t.Errorf("schedule entries = %d, want 2", len(set.Configs[0].Schedule))
	}
}

func TestLoadRequiresWorkflowSource(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{name: "no source", config: "namespace: shop\n"},
		{name: "empty maps", config: "namespace: shop\ntriggers: {}\nschedule: {}\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", tt.config)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if !strings.Contains(err.Error(), "trigger") || !strings.Contains(err.Error(), "schedule") {
				t.Errorf("error %q does not name triggers and schedule", err)
			}
		})
	}
}
