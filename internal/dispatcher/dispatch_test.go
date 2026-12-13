package dispatcher

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestWorkflowNameIsDeterministicAndFitsLimit(t *testing.T) {
	long := strings.Repeat("orders-created-", 10)
	first := WorkflowName(long, "octoba", "2026-12-02T12:00:00Z", 42)
	second := WorkflowName(long, "octoba", "2026-12-02T12:00:00Z", 42)

	if first != second {
		t.Errorf("WorkflowName() = %q then %q, want a deterministic name", first, second)
	}
	if len(first) > maxWorkflowNameLength {
		t.Errorf("WorkflowName() length = %d, want at most %d", len(first), maxWorkflowNameLength)
	}
	if !strings.HasPrefix(first, "orders-created-") {
		t.Errorf("WorkflowName() = %q, want it to keep the configured name prefix", first)
	}
	if first == long {
		t.Errorf("WorkflowName() = %q, want a hash suffix", first)
	}
}

func TestWorkflowNameChangesWithEachInput(t *testing.T) {
	base := WorkflowName("orders-created", "octoba", "2026-12-02T12:00:00Z", 42)
	values := []string{
		WorkflowName("orders-shipped", "octoba", "2026-12-02T12:00:00Z", 42),
		WorkflowName("orders-created", "other", "2026-12-02T12:00:00Z", 42),
		WorkflowName("orders-created", "octoba", "2026-12-03T12:00:00Z", 42),
		WorkflowName("orders-created", "octoba", "2026-12-02T12:00:00Z", 43),
	}
	for _, value := range values {
		if value == base {
			t.Errorf("WorkflowName() = %q, want a different name for different inputs", value)
		}
	}
}

func TestRenderWorkflowHasNoOwnerReference(t *testing.T) {
	workflow := RenderWorkflow(Workflow{
		Name:      "orders-created-abc12345",
		Namespace: "orders",
		Template:  "orders-created",
	})

	if references := workflow.GetOwnerReferences(); len(references) != 0 {
		t.Errorf("owner references = %+v, want none so a trigger run survives config deletion", references)
	}
}

func TestRenderWorkflowUsesTemplateAndParameters(t *testing.T) {
	workflow := RenderWorkflow(Workflow{
		Name:      "orders-created-abc12345",
		Namespace: "orders",
		Template:  "orders-created",
		Parameters: map[string]string{
			"stream":    "octoba",
			"epoch":     "2026-12-02T12:00:00Z",
			"sequence":  "42",
			"subject":   "orders.created",
			"namespace": "orders",
			"name":      "orders-created",
		},
	})

	if workflow.GetAPIVersion() != WorkflowAPIVersion || workflow.GetKind() != WorkflowKind {
		t.Errorf("type = %s %s, want %s %s", workflow.GetAPIVersion(), workflow.GetKind(), WorkflowAPIVersion, WorkflowKind)
	}
	if workflow.GetName() != "orders-created-abc12345" || workflow.GetNamespace() != "orders" {
		t.Errorf("metadata = %q/%q, want orders-created-abc12345/orders", workflow.GetNamespace(), workflow.GetName())
	}

	template, found, err := unstructured.NestedString(workflow.Object, "spec", "workflowTemplateRef", "name")
	if err != nil || !found || template != "orders-created" {
		t.Errorf("workflowTemplateRef.name = %q, %t, %v, want orders-created", template, found, err)
	}

	parameters, found, err := unstructured.NestedSlice(workflow.Object, "spec", "arguments", "parameters")
	if err != nil || !found {
		t.Fatalf("read parameters: found %t, error %v", found, err)
	}
	if len(parameters) != 6 {
		t.Fatalf("parameters = %v, want 6", parameters)
	}
	first := parameters[0].(map[string]any)
	if first["name"] != "stream" || first["value"] != "octoba" {
		t.Errorf("first parameter = %v, want stream=octoba", first)
	}
}
