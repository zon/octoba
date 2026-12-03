//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDispatchCreatesOneWorkflowForEachMatch(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
  orders-any:
    namespace: orders-v2
    patterns:
      orders.*: 1
  billing-created:
    namespace: billing
    patterns:
      billing.created: 1
`)
	workflows := newFakeWorkflowCreator()

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 42,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged")
	}
	if len(workflows.workflows) != 2 {
		t.Fatalf("created %d Workflows, want 2: %v", len(workflows.workflows), workflows.order)
	}
	if workflow := workflows.workflowFor("orders-created"); workflow == nil {
		t.Fatal("orders-created Workflow was not created")
	} else {
		if workflow.Namespace != "orders" || workflow.Template != "orders-created" {
			t.Errorf("orders-created = %+v, want namespace orders and its template", workflow)
		}
	}
	if workflow := workflows.workflowFor("orders-any"); workflow == nil {
		t.Fatal("orders-any Workflow was not created")
	} else {
		if workflow.Namespace != "orders-v2" || workflow.Template != "orders-any" {
			t.Errorf("orders-any = %+v, want namespace orders-v2 and its template", workflow)
		}
	}
	if workflow := workflows.workflowFor("billing-created"); workflow != nil {
		t.Errorf("billing-created Workflow was created for a non-matching subject: %+v", workflow)
	}
}

func TestDispatchSharedPatternsCreateOneWorkflowEach(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  first:
    namespace: orders
    patterns:
      orders.created: 10
  second:
    namespace: orders
    patterns:
      orders.created: 20
      orders.*: 20
`)
	workflows := newFakeWorkflowCreator()

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 30,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged")
	}
	if len(workflows.workflows) != 2 {
		t.Fatalf("created %d Workflows, want 2: %v", len(workflows.workflows), workflows.order)
	}
	if len(result.Matched) != 2 || result.Matched[0] != "first" || result.Matched[1] != "second" {
		t.Errorf("matched workflows = %v, want [first second]", result.Matched)
	}
}

func TestDispatchNonMatchingMessageIsAcknowledged(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "billing.created",
		Sequence: 42,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("non-matching message was not acknowledged")
	}
	if len(result.Matched) != 0 || len(result.Created) != 0 {
		t.Errorf("result = %+v, want no matched or created workflows", result)
	}
	if len(workflows.workflows) != 0 {
		t.Errorf("created %d Workflows, want none", len(workflows.workflows))
	}
}

func TestDispatchGatesWorkflowsOnActivationSequence(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 100
`)
	workflows := newFakeWorkflowCreator()

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 99,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message below the activation sequence was not acknowledged")
	}
	if len(result.Matched) != 0 || len(workflows.workflows) != 0 {
		t.Errorf("result = %+v with %d Workflows, want no match", result, len(workflows.workflows))
	}
}

func TestDispatchPassesWorkflowParameters(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()

	if _, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 42,
	}); err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}

	workflow := workflows.workflowFor("orders-created")
	if workflow == nil {
		t.Fatal("orders-created Workflow was not created")
	}
	want := map[string]string{
		"stream":    "octoba",
		"epoch":     "2026-12-02T12:00:00Z",
		"sequence":  "42",
		"subject":   "orders.created",
		"namespace": "orders",
		"name":      "orders-created",
	}
	if len(workflow.Parameters) != len(want) {
		t.Fatalf("parameters = %v, want %v", workflow.Parameters, want)
	}
	for name, value := range want {
		if workflow.Parameters[name] != value {
			t.Errorf("parameter %q = %q, want %q", name, workflow.Parameters[name], value)
		}
	}
}

func TestDispatchRedeliveryReusesExistingWorkflow(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	message := Message{Subject: "orders.created", Sequence: 42}

	first, err := Dispatch(context.Background(), workflows, "octoba", config, message)
	if err != nil {
		t.Fatalf("first Dispatch() error = %v", err)
	}
	second, err := Dispatch(context.Background(), workflows, "octoba", config, message)
	if err != nil {
		t.Fatalf("second Dispatch() error = %v", err)
	}
	if !first.Acknowledged || !second.Acknowledged {
		t.Errorf("acknowledged = %t/%t, want both true", first.Acknowledged, second.Acknowledged)
	}
	if len(second.Created) != 1 || second.Created[0] != "orders-created" {
		t.Errorf("redelivery created = %v, want the existing workflow counted", second.Created)
	}
	if len(workflows.workflows) != 1 {
		t.Errorf("stored %d Workflows, want 1", len(workflows.workflows))
	}
	if workflows.createCount("orders-created") != 1 {
		t.Errorf("create calls = %d, want the existing workflow to stay untouched", workflows.createCount("orders-created"))
	}
}

func TestDispatchRecreatesWorkflowRemovedByTTL(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	message := Message{Subject: "orders.created", Sequence: 42}

	if _, err := Dispatch(context.Background(), workflows, "octoba", config, message); err != nil {
		t.Fatalf("first Dispatch() error = %v", err)
	}
	workflow := workflows.workflowFor("orders-created")
	if workflow == nil {
		t.Fatal("orders-created Workflow was not created")
	}
	workflows.remove(workflow.Name)

	result, err := Dispatch(context.Background(), workflows, "octoba", config, message)
	if err != nil {
		t.Fatalf("second Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the Workflow was recreated")
	}
	if workflows.workflowFor("orders-created") == nil {
		t.Error("Workflow was not recreated after its TTL removed it")
	}
}

func TestDispatchWorkflowNameFitsKubernetesLimit(t *testing.T) {
	longName := strings.Repeat("orders-created-", 10)
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  `+longName+`:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()

	if _, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 42,
	}); err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}

	workflow := workflows.workflowFor(longName)
	if workflow == nil {
		t.Fatal("workflow was not created")
	}
	if len(workflow.Name) > maxWorkflowNameLength {
		t.Errorf("Workflow name %q has length %d, want at most %d", workflow.Name, len(workflow.Name), maxWorkflowNameLength)
	}
	if len(workflow.Name) == len(longName) {
		t.Errorf("Workflow name = %q, want a truncated name with a hash", workflow.Name)
	}
}

func TestDispatchSharedPatternAcrossConfigs(t *testing.T) {
	data := `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`
	first := newFakeWorkflowCreator()
	second := newFakeWorkflowCreator()
	message := Message{Subject: "orders.created", Sequence: 42}

	for _, workflows := range []*fakeWorkflowCreator{first, second} {
		result, err := Dispatch(context.Background(), workflows, "octoba", dispatchConfig(t, data), message)
		if err != nil {
			t.Fatalf("Dispatch() error = %v", err)
		}
		if !result.Acknowledged {
			t.Error("message was not acknowledged")
		}
	}
	if len(first.workflows) != 1 || len(second.workflows) != 1 {
		t.Errorf("created %d and %d Workflows, want one for each config", len(first.workflows), len(second.workflows))
	}
}

func TestDispatchAcknowledgesOnlyWhenEveryMatchResolves(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  first:
    namespace: orders
    patterns:
      orders.created: 1
  second:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["second"] = errors.New("create failed")
	message := Message{Subject: "orders.created", Sequence: 42}

	result, err := Dispatch(context.Background(), workflows, "octoba", config, message)
	if err == nil {
		t.Fatal("Dispatch() error = nil, want the create failure")
	}
	if result.Acknowledged {
		t.Error("message was acknowledged while a matching workflow was unresolved")
	}
	if len(result.Created) != 1 || result.Created[0] != "first" {
		t.Errorf("created = %v, want only first", result.Created)
	}

	delete(workflows.failures, "second")
	result, err = Dispatch(context.Background(), workflows, "octoba", config, message)
	if err != nil {
		t.Fatalf("second Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after every workflow resolved")
	}
	if len(result.Created) != 2 {
		t.Errorf("created = %v, want both workflows resolved", result.Created)
	}
}

func TestDispatchWithoutWorkflowCreatorLeavesMessageUnacknowledged(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)

	result, err := Dispatch(context.Background(), nil, "octoba", config, Message{
		Subject:  "orders.created",
		Sequence: 42,
	})
	if err == nil {
		t.Fatal("Dispatch() error = nil, want a missing creator error")
	}
	if result.Acknowledged {
		t.Error("message was acknowledged without a Workflow creator")
	}
}

func dispatchConfig(t *testing.T, data string) Config {
	t.Helper()

	config, err := readConfig(testConfigMap("octoba", "orders-dispatcher", data))
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	return config
}

type fakeWorkflowCreator struct {
	workflows map[string]Workflow
	order     []string
	failures  map[string]error
	creates   map[string]int
}

func newFakeWorkflowCreator() *fakeWorkflowCreator {
	return &fakeWorkflowCreator{
		workflows: make(map[string]Workflow),
		failures:  make(map[string]error),
		creates:   make(map[string]int),
	}
}

func (f *fakeWorkflowCreator) CreateWorkflow(ctx context.Context, workflow Workflow) error {
	f.creates[workflow.Template]++
	if err := f.failures[workflow.Template]; err != nil {
		return err
	}
	if _, exists := f.workflows[workflow.Name]; !exists {
		f.order = append(f.order, workflow.Name)
	}
	f.workflows[workflow.Name] = workflow
	return nil
}

func (f *fakeWorkflowCreator) WorkflowExists(ctx context.Context, name, namespace string) (bool, error) {
	_, exists := f.workflows[name]
	return exists, nil
}

func (f *fakeWorkflowCreator) workflowFor(template string) *Workflow {
	for _, workflow := range f.workflows {
		if workflow.Template == template {
			workflow := workflow
			return &workflow
		}
	}
	return nil
}

func (f *fakeWorkflowCreator) createCount(template string) int {
	return f.creates[template]
}

func (f *fakeWorkflowCreator) remove(name string) {
	delete(f.workflows, name)
}
