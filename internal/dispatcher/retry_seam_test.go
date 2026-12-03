//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestDispatchRetriesOnlyUnresolvedWorkflows(t *testing.T) {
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
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  1,
	}
	options := DispatchOptions{Attempts: 3, Timeout: time.Hour, Now: now}

	first, err := Dispatch(context.Background(), workflows, "octoba", config, message, options)
	if err == nil {
		t.Fatal("first Dispatch() error = nil, want the create failure")
	}
	if first.Acknowledged {
		t.Error("message was acknowledged while second was unresolved")
	}

	delete(workflows.failures, "second")
	message.Delivery = 2
	second, err := Dispatch(context.Background(), workflows, "octoba", config, message, options)
	if err != nil {
		t.Fatalf("second Dispatch() error = %v", err)
	}
	if !second.Acknowledged {
		t.Error("message was not acknowledged after the retry succeeded")
	}
	if workflows.createCount("first") != 1 {
		t.Errorf("first create calls = %d, want the resolved workflow to stay untouched", workflows.createCount("first"))
	}
	if workflows.createCount("second") != 2 {
		t.Errorf("second create calls = %d, want one failure and one retry", workflows.createCount("second"))
	}
	if len(second.Created) != 2 {
		t.Errorf("created = %v, want both workflows resolved", second.Created)
	}
}

func TestDispatchAttemptsExhaustedPublishesDeadLetter(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeDeadLetterPublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	}

	result, err := Dispatch(context.Background(), workflows, "octoba", config, message, DispatchOptions{
		Attempts:    2,
		Timeout:     time.Hour,
		Now:         now,
		DeadLetters: publisher,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the dead letter")
	}
	if len(publisher.deadLetters) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.deadLetters))
	}
	deadLetter := publisher.deadLetters[0]
	if deadLetter.Workflow != "orders-created" || deadLetter.Namespace != "orders" {
		t.Errorf("dead letter = %+v, want orders-created in orders", deadLetter)
	}
	if deadLetter.Attempt != 2 {
		t.Errorf("dead-letter attempt = %d, want 2", deadLetter.Attempt)
	}
	if workflows.createCount("orders-created") != 1 {
		t.Errorf("create calls = %d, want only the last allowed attempt", workflows.createCount("orders-created"))
	}
}

func TestDispatchAttemptsExhaustedAbandonsWorkflowWithoutDeadLetter(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	metrics := &fakeDispatchMetrics{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	}, DispatchOptions{
		Attempts: 2,
		Timeout:  time.Hour,
		Now:      now,
		Metrics:  metrics,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the workflow was abandoned")
	}
	if !slices.Equal(metrics.abandoned, []string{"orders-created"}) {
		t.Errorf("abandoned = %v, want [orders-created]", metrics.abandoned)
	}
	if !slices.Equal(result.Abandoned, []string{"orders-created"}) {
		t.Errorf("result abandoned = %v, want [orders-created]", result.Abandoned)
	}
}

func TestDispatchTimeoutStopsCreatingWorkflows(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeDeadLetterPublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-2 * time.Hour),
		Delivery:  1,
	}, DispatchOptions{
		Attempts:    5,
		Timeout:     time.Hour,
		Now:         now,
		DeadLetters: publisher,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("timed-out message was not acknowledged")
	}
	if workflows.createCount("orders-created") != 0 {
		t.Errorf("create calls = %d, want none after the timeout", workflows.createCount("orders-created"))
	}
	if len(publisher.deadLetters) != 1 {
		t.Errorf("published %d dead letters, want 1", len(publisher.deadLetters))
	}
}

func TestDispatchRestartKeepsDeliveryCount(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeDeadLetterPublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	}
	settings := Settings{DispatchAttempts: 3, DispatchTimeout: time.Hour}

	first := retryReconciler(workflows, settings, now)
	first.DeadLetters = publisher
	result, err := first.dispatchMessage(context.Background(), config, message)
	if err == nil {
		t.Fatal("first Dispatch() error = nil, want the create failure")
	}
	if result.Acknowledged {
		t.Error("delivery below the attempt limit was acknowledged")
	}

	// The restarted dispatcher sees the delivery count NATS kept.
	message.Delivery = 3
	second := retryReconciler(workflows, settings, now)
	second.DeadLetters = publisher
	result, err = second.dispatchMessage(context.Background(), config, message)
	if err != nil {
		t.Fatalf("restarted Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message at the kept delivery count was not acknowledged")
	}
	if len(publisher.deadLetters) != 1 {
		t.Errorf("published %d dead letters, want the kept count to reach the limit", len(publisher.deadLetters))
	}
	if workflows.createCount("orders-created") != 2 {
		t.Errorf("create calls = %d, want the failure and the last attempt", workflows.createCount("orders-created"))
	}
}

func TestDispatchRestartKeepsDeadlineFromSourceTimestamp(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeDeadLetterPublisher{}
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: start,
		Delivery:  1,
	}
	settings := Settings{DispatchAttempts: 5, DispatchTimeout: time.Hour}

	first := retryReconciler(workflows, settings, start)
	first.DeadLetters = publisher
	if _, err := first.dispatchMessage(context.Background(), config, message); err == nil {
		t.Fatal("first Dispatch() error = nil, want the create failure")
	}

	// A restart measures the timeout from the source timestamp, not the restart time.
	message.Delivery = 2
	second := retryReconciler(workflows, settings, start.Add(2*time.Hour))
	second.DeadLetters = publisher
	result, err := second.dispatchMessage(context.Background(), config, message)
	if err != nil {
		t.Fatalf("restarted Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("timed-out message was not acknowledged")
	}
	if workflows.createCount("orders-created") != 1 {
		t.Errorf("create calls = %d, want no create after the source deadline", workflows.createCount("orders-created"))
	}
	if len(publisher.deadLetters) != 1 {
		t.Errorf("published %d dead letters, want 1", len(publisher.deadLetters))
	}
}

func TestDispatchReplacementResetsDeliveryCount(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeDeadLetterPublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	}
	settings := Settings{DispatchAttempts: 2, DispatchTimeout: time.Hour}
	reconciler := retryReconciler(workflows, settings, now)
	reconciler.DeadLetters = publisher

	result, err := reconciler.dispatchMessage(context.Background(), config, message)
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged || len(publisher.deadLetters) != 1 {
		t.Fatalf("first result = %+v with %d dead letters, want it resolved", result, len(publisher.deadLetters))
	}

	// A replacement consumer starts the delivery count again at one.
	message.Delivery = 1
	result, err = reconciler.dispatchMessage(context.Background(), config, message)
	if err == nil {
		t.Fatal("replacement Dispatch() error = nil, want the create failure")
	}
	if result.Acknowledged {
		t.Error("replacement attempt was acknowledged before the attempt limit")
	}
	if len(publisher.deadLetters) != 1 {
		t.Errorf("published %d dead letters, want the replacement to retry instead", len(publisher.deadLetters))
	}
	if workflows.createCount("orders-created") != 2 {
		t.Errorf("create calls = %d, want the replacement to try again", workflows.createCount("orders-created"))
	}
}

func retryReconciler(workflows *fakeWorkflowCreator, settings Settings, now time.Time) *Reconciler {
	return &Reconciler{
		Workflows:  workflows,
		StreamName: "octoba",
		Settings:   settings,
		Clock:      fakeClock{now: now},
	}
}

type fakeClock struct {
	now time.Time
}

func (c fakeClock) Now() time.Time {
	return c.now
}

type fakeDeadLetterPublisher struct {
	deadLetters []DispatchDeadLetter
	err         error
}

func (p *fakeDeadLetterPublisher) PublishDispatchDeadLetter(ctx context.Context, deadLetter DispatchDeadLetter) error {
	if p.err != nil {
		return p.err
	}
	p.deadLetters = append(p.deadLetters, deadLetter)
	return nil
}

type fakeDispatchMetrics struct {
	abandoned        []string
	deadLetterFailed []string
}

func (m *fakeDispatchMetrics) IncDispatchAbandoned(workflow string) {
	m.abandoned = append(m.abandoned, workflow)
}

func (m *fakeDispatchMetrics) IncDeadLetterFailed(workflow string) {
	m.deadLetterFailed = append(m.deadLetterFailed, workflow)
}
