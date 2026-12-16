package apply

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestConvertConfigCopiesWebhooks(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
webhooks:
  github.zon/octoba.pr-comment:
    events: [Issue_Comment, issue_comment, Push]
    filters:
      require:
        - path: sender.login
          values: [zon]
      reject:
        - path: sender.login
          values: ["dependabot[bot]"]
  github.zon/octoba.push: {}
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	if len(got.Spec.Webhooks) != 2 {
		t.Fatalf("webhooks = %#v, want two webhooks", got.Spec.Webhooks)
	}

	comment := got.Spec.Webhooks[0]
	if comment.Subject != "github.zon/octoba.pr-comment" {
		t.Errorf("first subject = %q, want github.zon/octoba.pr-comment", comment.Subject)
	}
	if want := []string{"issue_comment", "push"}; !reflect.DeepEqual(comment.Events, want) {
		t.Errorf("first events = %v, want %v", comment.Events, want)
	}
	wantFilters := config.Filters{
		Require: []config.Filter{{Path: "sender.login", Values: []string{"zon"}}},
		Reject:  []config.Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
	}
	if !reflect.DeepEqual(comment.Filters, wantFilters) {
		t.Errorf("first filters = %#v, want %#v", comment.Filters, wantFilters)
	}

	push := got.Spec.Webhooks[1]
	if push.Subject != "github.zon/octoba.push" {
		t.Errorf("second subject = %q, want github.zon/octoba.push", push.Subject)
	}
	if len(push.Events) != 0 {
		t.Errorf("second events = %v, want none", push.Events)
	}
	if len(push.Filters.Require) != 0 || len(push.Filters.Reject) != 0 {
		t.Errorf("second filters = %#v, want none", push.Filters)
	}
}

func TestConvertConfigMarshalsWebhookSubject(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
webhooks:
  github.zon/octoba.push:
    events: [push]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	spec := raw["spec"].(map[string]any)
	webhooks, ok := spec["webhooks"].([]any)
	if !ok || len(webhooks) != 1 {
		t.Fatalf("spec.webhooks = %#v, want one webhook", spec["webhooks"])
	}
	webhook := webhooks[0].(map[string]any)
	if webhook["subject"] != "github.zon/octoba.push" {
		t.Errorf("subject = %#v, want github.zon/octoba.push", webhook["subject"])
	}
	if events, ok := webhook["events"].([]any); !ok || len(events) != 1 || events[0] != "push" {
		t.Errorf("events = %#v, want [push]", webhook["events"])
	}
}
