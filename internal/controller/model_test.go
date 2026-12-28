package controller

import (
	"testing"

	"github.com/zon/octoba/internal/apply"
)

func TestRenderResourcesIncludesWorkflowModelInWorkConfig(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[1].Model = "openai/gpt-5"

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	root := readWorkConfig(t, findWorkConfigMap(t, rendered, "orders-created-work"))
	if root.Model != "anthropic/claude-sonnet" {
		t.Errorf("prompt work model = %q, want root model", root.Model)
	}
	override := readWorkConfig(t, findWorkConfigMap(t, rendered, "orders-manual-work"))
	if override.Model != "openai/gpt-5" {
		t.Errorf("command work model = %q, want workflow model", override.Model)
	}
}

func TestRenderResourcesIncludesScheduleModelInWorkConfig(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"run"},
		Model:   "openai/gpt-5",
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	work := readWorkConfig(t, findWorkConfigMap(t, rendered, "weekday-report-work"))
	if work.Model != "openai/gpt-5" {
		t.Errorf("schedule work model = %q, want workflow model", work.Model)
	}
}
