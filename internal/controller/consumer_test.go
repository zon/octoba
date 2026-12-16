package controller

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
	"k8s.io/client-go/kubernetes/fake"
)

func TestReconcileCreatesConsumerWithDocumentedSettings(t *testing.T) {
	cfg := testConfig()
	stream := testConsumerStream(100, nil)
	reconciler, _, status := testConsumerReconciler(cfg, stream, newFakeConsumerClient())

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerName(cfg)
	config := reconciler.Consumers.(*fakeConsumerClient).config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.Durable != name || config.Name != name {
		t.Errorf("consumer name = %q/%q, want %q", config.Durable, config.Name, name)
	}
	if config.Description != "github.com/zon/orders" {
		t.Errorf("description = %q, want the repository", config.Description)
	}
	if config.DeliverPolicy != nats.DeliverByStartSequencePolicy {
		t.Errorf("deliver policy = %v, want by start sequence", config.DeliverPolicy)
	}
	if config.OptStartSeq != 101 {
		t.Errorf("start sequence = %d, want 101", config.OptStartSeq)
	}
	if config.AckPolicy != nats.AckExplicitPolicy {
		t.Errorf("ack policy = %v, want explicit", config.AckPolicy)
	}
	if config.AckWait != time.Hour+TimeoutAddedToAckWait {
		t.Errorf("ack wait = %s, want the dispatch timeout plus a minute", config.AckWait)
	}
	if config.MaxDeliver != -1 {
		t.Errorf("max deliver = %d, want -1", config.MaxDeliver)
	}
	if config.MaxAckPending != 1 {
		t.Errorf("max ack pending = %d, want 1", config.MaxAckPending)
	}
	wantFilters := []string{"orders.created", "orders.manual"}
	if !reflect.DeepEqual(config.FilterSubjects, wantFilters) {
		t.Errorf("filters = %v, want %v", config.FilterSubjects, wantFilters)
	}

	if status.last.Status.Consumer != name {
		t.Errorf("status consumer = %q, want %q", status.last.Status.Consumer, name)
	}
	if status.last.Status.Resume != 101 {
		t.Errorf("status resume = %d, want 101", status.last.Status.Resume)
	}
}

func TestReconcileAttachesToMatchingConsumerWithoutReplacing(t *testing.T) {
	cfg := testConfig()
	stream := testConsumerStream(100, nil)
	consumers := newFakeConsumerClient()
	reconciler, _, _ := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	name := ConsumerName(cfg)
	consumers.consumers[name].AckFloor.Stream = 120
	adds := consumers.count("add " + name)
	deletes := consumers.count("delete " + name)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if got := consumers.count("add " + name); got != adds {
		t.Errorf("adds = %d, want %d", got, adds)
	}
	if got := consumers.count("delete " + name); got != deletes {
		t.Errorf("deletes = %d, want %d", got, deletes)
	}
}

func TestReconcileReplacementKeepsUnchangedBacklogPosition(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	stream := testConsumerStream(200, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.old"},
			OptStartSeq:    1,
		},
		AckFloor: nats.SequenceInfo{Stream: 99},
	}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not replaced", name)
	}
	if config.OptStartSeq != 100 {
		t.Errorf("start sequence = %d, want the old position 100", config.OptStartSeq)
	}
	wantFilters := []string{"orders.created", "orders.manual"}
	if !reflect.DeepEqual(config.FilterSubjects, wantFilters) {
		t.Errorf("filters = %v, want only the new filters %v", config.FilterSubjects, wantFilters)
	}
	if status.last.Status.Resume != 100 {
		t.Errorf("status resume = %d, want 100", status.last.Status.Resume)
	}
	if !reflect.DeepEqual(consumers.events[len(consumers.events)-3:], []string{
		"info " + name,
		"delete " + name,
		"add " + name,
	}) {
		t.Errorf("consumer operations = %v, want inspect, delete, add", consumers.events)
	}
}

func TestReconcileChangedPatternStartsAtActivation(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	cfg.Spec.Triggers[0].Subjects = []string{"orders.updated"}
	stream := testConsumerStream(149, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
		AckFloor: nats.SequenceInfo{Stream: 200},
	}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not replaced", name)
	}
	if config.OptStartSeq != 150 {
		t.Errorf("start sequence = %d, want the changed activation 150", config.OptStartSeq)
	}
	wantFilters := []string{"orders.manual", "orders.updated"}
	if !reflect.DeepEqual(config.FilterSubjects, wantFilters) {
		t.Errorf("filters = %v, want %v", config.FilterSubjects, wantFilters)
	}
	if status.last.Status.Resume != 150 {
		t.Errorf("status resume = %d, want 150", status.last.Status.Resume)
	}
}

func TestReconcileMissingConsumerStartsAtResume(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 42)
	stream := testConsumerStream(300, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerName(cfg)
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 42 {
		t.Errorf("start sequence = %d, want the saved resume 42", config.OptStartSeq)
	}
	if status.last.Status.Resume != 42 {
		t.Errorf("status resume = %d, want 42", status.last.Status.Resume)
	}
}

func TestReconcileMissingConsumerStatusStartsAtActivation(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 40)
	cfg.Status.Consumer = ""
	cfg.Status.Resume = 0
	stream := testConsumerStream(300, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerName(cfg)
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 40 {
		t.Errorf("start sequence = %d, want the earliest activation 40", config.OptStartSeq)
	}
	if status.last.Status.Resume != 40 {
		t.Errorf("status resume = %d, want 40", status.last.Status.Resume)
	}
}

func TestReconcileDeletesPreviousConsumerWhenNameChanges(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	oldName := ConsumerName(cfg)
	cfg.Labels[apply.PartOfLabel] = "github.com/zon/other"
	newName := ConsumerName(cfg)
	stream := testConsumerStream(200, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	consumers.consumers[oldName] = &nats.ConsumerInfo{
		Name: oldName,
		Config: nats.ConsumerConfig{
			Durable:        oldName,
			FilterSubjects: []string{"orders.created", "orders.manual"},
		},
	}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if consumers.has(oldName) {
		t.Errorf("consumer %q still exists, want the previous consumer deleted", oldName)
	}
	if consumers.config(newName) == nil {
		t.Errorf("consumer %q was not created", newName)
	}
	if got := status.last.Status.Consumer; got != newName {
		t.Errorf("status consumer = %q, want %q", got, newName)
	}
}

func TestReconcileDeletesPreviousConsumerWithoutWorkflowPatterns(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].Subjects = nil
	cfg.Spec.Triggers[1].Subjects = nil
	oldName := ConsumerName(cfg)
	cfg.Status.Consumer = oldName
	cfg.Labels[apply.PartOfLabel] = "github.com/zon/other"
	newName := ConsumerName(cfg)
	consumers := newFakeConsumerClient()
	consumers.consumers[oldName] = &nats.ConsumerInfo{Name: oldName}
	reconciler := &Reconciler{Cluster: testCluster(), Consumers: consumers}

	if err := reconciler.reconcileConsumer(
		context.Background(),
		cfg,
		consumerStatusOf(cfg),
		nil,
	); err != nil {
		t.Fatalf("reconcileConsumer() error = %v", err)
	}
	if consumers.has(oldName) {
		t.Errorf("consumer %q still exists, want the previous consumer deleted", oldName)
	}
	if consumers.has(newName) {
		t.Errorf("consumer %q exists, want no consumer without workflow patterns", newName)
	}
	if cfg.Status.Consumer != "" {
		t.Errorf("status consumer = %q, want empty", cfg.Status.Consumer)
	}
}

func TestReconcileWritesStatusBeforeReplacingConsumer(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	cfg.Spec.Triggers[0].Subjects = []string{"orders.updated"}
	stream := testConsumerStream(149, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
		},
	}
	reconciler, _, _ := testConsumerReconciler(cfg, stream, consumers)
	reconciler.Status = &recordingStatus{events: &consumers.events}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	want := []string{"info " + name, "status", "delete " + name, "add " + name}
	if len(consumers.events) < len(want) || !reflect.DeepEqual(consumers.events[:len(want)], want) {
		t.Errorf("events = %v, want the status write before the consumer replacement %v", consumers.events, want)
	}
}

func TestReconcileFinishesReplacementAfterFailedDelete(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
	}
	consumers.deleteErr = errors.New("delete failed")
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err == nil {
		t.Fatal("first Reconcile() error = nil, want a delete failure")
	}
	if status.last.Status.Epoch != "2026-12-02T12:00:00Z" || status.last.Status.Resume != 6 {
		t.Fatalf("persisted status = epoch %q resume %d, want new epoch and resume 6", status.last.Status.Epoch, status.last.Status.Resume)
	}
	if !consumers.has(name) || consumers.config(name).OptStartSeq != 100 {
		t.Fatalf("old consumer was not kept after the failed delete")
	}

	consumers.deleteErr = nil
	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if config.OptStartSeq != 6 {
		t.Errorf("start sequence = %d, want the persisted resume 6", config.OptStartSeq)
	}
	if !reflect.DeepEqual(config.FilterSubjects, []string{"orders.created", "orders.manual"}) {
		t.Errorf("filters = %v, want the unchanged filters", config.FilterSubjects)
	}
	if status.last.Status.Resume != 6 {
		t.Errorf("status resume = %d, want 6", status.last.Status.Resume)
	}
}

func TestReconcileFinishesFilterReplacementAfterFailedDelete(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	cfg.Spec.Triggers[0].Subjects = []string{"orders.updated"}
	stream := testConsumerStream(149, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
		AckFloor: nats.SequenceInfo{Stream: 200},
	}
	consumers.deleteErr = errors.New("delete failed")
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err == nil {
		t.Fatal("first Reconcile() error = nil, want a delete failure")
	}
	if status.last.Status.Resume != 150 {
		t.Fatalf("persisted resume = %d, want 150", status.last.Status.Resume)
	}

	consumers.deleteErr = nil
	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if config.OptStartSeq != 150 {
		t.Errorf("start sequence = %d, want the persisted resume 150", config.OptStartSeq)
	}
	if !reflect.DeepEqual(config.FilterSubjects, []string{"orders.manual", "orders.updated"}) {
		t.Errorf("filters = %v, want the new filters", config.FilterSubjects)
	}
}

func TestReconcileReplacesConsumerWhenWorkflowSetChanges(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	cfg.Spec.Triggers[0].Name = "orders-renamed"
	stream := testConsumerStream(149, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
		AckFloor: nats.SequenceInfo{Stream: 200},
	}
	reconciler, _, _ := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if got := consumers.count("delete " + name); got != 1 {
		t.Errorf("deletes = %d, want the consumer replaced for the workflow set change", got)
	}
	if got := consumers.count("add " + name); got != 1 {
		t.Errorf("adds = %d, want a new consumer", got)
	}
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 150 {
		t.Errorf("start sequence = %d, want the renamed workflow activation 150", config.OptStartSeq)
	}
}

func TestReconcileReplacesConsumerWhenStreamEpochChanges(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
	}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if got := consumers.count("delete " + name); got != 1 {
		t.Errorf("deletes = %d, want the consumer replaced for the new stream epoch", got)
	}
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 6 {
		t.Errorf("start sequence = %d, want the new stream activation 6", config.OptStartSeq)
	}
	if status.last.Status.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want the stream epoch", status.last.Status.Epoch)
	}
}

func TestReconcileReplacesConsumerAfterStreamRecreation(t *testing.T) {
	cfg := testConfig()
	cfg.Generation = 3
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
		AckFloor: nats.SequenceInfo{Stream: 99},
	}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if got := consumers.count("delete " + name); got != 1 {
		t.Errorf("deletes = %d, want the consumer replaced for the recreated stream", got)
	}
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 6 {
		t.Errorf("start sequence = %d, want the recreated stream activation 6", config.OptStartSeq)
	}
	if !reflect.DeepEqual(config.FilterSubjects, []string{"orders.created", "orders.manual"}) {
		t.Errorf("filters = %v, want the unchanged filters", config.FilterSubjects)
	}
	if status.last.Status.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want the recreated stream epoch", status.last.Status.Epoch)
	}
	if status.last.Status.Resume != 6 {
		t.Errorf("resume = %d, want 6", status.last.Status.Resume)
	}
	for _, name := range []string{"orders-created", "orders-manual"} {
		pattern := "orders.created"
		if name == "orders-manual" {
			pattern = "orders.manual"
		}
		if got := status.last.Status.Patterns[name][pattern]; got != 6 {
			t.Errorf("%s activation = %d, want 6", pattern, got)
		}
	}
	if status.last.Generation != 3 || status.last.Status.ObservedGeneration != 3 {
		t.Errorf(
			"generation = %d observed %d, want the unchanged generation 3",
			status.last.Generation,
			status.last.Status.ObservedGeneration,
		)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
}

func TestReconcileCreatesMissingConsumerAtRecreatedStreamActivation(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerName(cfg)
	config := consumers.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.OptStartSeq != 6 {
		t.Errorf("start sequence = %d, want the recreated stream activation 6", config.OptStartSeq)
	}
	if status.last.Status.Resume != 6 {
		t.Errorf("resume = %d, want 6", status.last.Status.Resume)
	}
}

func TestReconcileRetriesRecreatedStreamWithoutStaleResume(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	consumers.infoErr = errors.New("consumer API failed")
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err == nil {
		t.Fatal("first Reconcile() error = nil, want a consumer failure")
	}
	if status.last.Status.Epoch != "2026-12-02T12:00:00Z" {
		t.Fatalf("persisted epoch = %q, want the recreated stream epoch", status.last.Status.Epoch)
	}
	if status.last.Status.Resume != 0 {
		t.Fatalf("persisted resume = %d, want 0 after the stream epoch changes", status.last.Status.Resume)
	}

	consumers.infoErr = nil
	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	config := consumers.config(ConsumerName(cfg))
	if config == nil {
		t.Fatalf("consumer %q was not created", ConsumerName(cfg))
	}
	if config.OptStartSeq != 1 {
		t.Errorf("start sequence = %d, want 1 instead of the stale resume 100", config.OptStartSeq)
	}
}

func TestReconcileReportsStreamEpochChangedWhileReplacingConsumer(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-01T12:00:00Z", 100)
	stream := testConsumerStream(5, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
		},
	}
	reconciler, _, _ := testConsumerReconciler(cfg, stream, consumers)
	history := &reasonStatus{}
	reconciler.Status = history

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	want := []string{ReasonStreamEpochChanged, ReasonReconciled}
	if !reflect.DeepEqual(history.reasons, want) {
		t.Errorf("status reasons = %v, want %v", history.reasons, want)
	}
}

func TestReconcileReportsConsumerFailure(t *testing.T) {
	cfg := testConfig()
	consumers := newFakeConsumerClient()
	consumers.infoErr = errors.New("consumer API failed")
	reconciler, _, status := testConsumerReconciler(cfg, testConsumerStream(0, nil), consumers)

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a consumer failure")
	}
	assertReady(t, status.last, "False", ReasonConsumerFailed)
}

func TestReconcileKeepsOldConsumerWhenFilterIsInvalid(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.old"},
		},
	}
	reconciler := &Reconciler{
		Cluster:   testCluster(),
		Consumers: consumers,
	}
	stream := &nats.StreamInfo{
		Config: nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.created"}},
	}

	err := reconciler.reconcileConsumer(
		context.Background(),
		cfg,
		consumerStatusOf(cfg),
		stream,
	)
	if err == nil {
		t.Fatal("reconcileConsumer() error = nil, want an invalid filter")
	}
	var condition *ConditionError
	if !errors.As(err, &condition) || condition.Reason != ReasonStreamRejectedSubject {
		t.Fatalf("reconcileConsumer() error = %T %v, want StreamRejectedSubject", err, err)
	}
	if got := consumers.count("delete " + name); got != 0 {
		t.Errorf("deletes = %d, want the old consumer kept", got)
	}
	if got := consumers.config(name); got == nil || !reflect.DeepEqual(got.FilterSubjects, []string{"orders.old"}) {
		t.Errorf("consumer = %+v, want the old filters", got)
	}
}

func TestReconcileDeletesConsumerWithoutWorkflowPatterns(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].Subjects = nil
	cfg.Spec.Triggers[1].Subjects = nil
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{Name: name}
	reconciler := &Reconciler{Cluster: testCluster(), Consumers: consumers}

	if err := reconciler.reconcileConsumer(
		context.Background(),
		cfg,
		consumerStatusOf(cfg),
		nil,
	); err != nil {
		t.Fatalf("reconcileConsumer() error = %v", err)
	}
	if consumers.has(name) {
		t.Errorf("consumer %q still exists, want it deleted", name)
	}
}

func TestStartSequence(t *testing.T) {
	previous := consumerStatus{
		consumer: "octoba-test",
		epoch:    "2026-12-02T12:00:00Z",
		patterns: subjects.Sequences{
			"orders-created": {"orders.created": 40},
			"orders-manual":  {"orders.manual": 101},
		},
	}

	tests := []struct {
		name        string
		oldPosition uint64
		current     consumerStatus
		want        uint64
	}{
		{
			name:        "unchanged keeps the old position",
			oldPosition: 100,
			current:     previous,
			want:        100,
		},
		{
			name:        "changed pattern starts at its activation",
			oldPosition: 201,
			current: consumerStatus{
				epoch: previous.epoch,
				patterns: subjects.Sequences{
					"orders-created": {"orders.updated": 150},
					"orders-manual":  {"orders.manual": 101},
				},
			},
			want: 150,
		},
		{
			name:        "added workflow starts at its activation",
			oldPosition: 10,
			current: consumerStatus{
				epoch: previous.epoch,
				patterns: subjects.Sequences{
					"orders-created": {"orders.created": 40},
					"orders-manual":  {"orders.manual": 101},
					"orders-other":   {"orders.other": 5},
				},
			},
			want: 5,
		},
		{
			name:        "epoch change treats every pattern as new",
			oldPosition: 201,
			current: consumerStatus{
				epoch: "2026-12-03T12:00:00Z",
				patterns: subjects.Sequences{
					"orders-created": {"orders.created": 1},
					"orders-manual":  {"orders.manual": 1},
				},
			},
			want: 1,
		},
		{
			name:        "removed workflow keeps the old position",
			oldPosition: 100,
			current: consumerStatus{
				epoch: previous.epoch,
				patterns: subjects.Sequences{
					"orders-created": {"orders.created": 40},
				},
			},
			want: 100,
		},
		{
			name:        "zero position is at least one",
			oldPosition: 0,
			current:     previous,
			want:        1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := startSequence(tt.oldPosition, previous, tt.current); got != tt.want {
				t.Errorf("startSequence() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestConfigFilters(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].Subjects = []string{"orders.created", "orders.*"}
	cfg.Spec.Triggers[1].Subjects = []string{"*.created", "orders.created"}

	got := ConfigFilters(cfg)
	want := []string{"*.created", "orders.*"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigFilters() = %v, want %v", got, want)
	}
	if filters := ConfigFilters(nil); filters != nil {
		t.Errorf("ConfigFilters(nil) = %v, want nil", filters)
	}
}

func testConsumerReconciler(
	cfg *apply.OctobaConfig,
	stream *controllerStream,
	consumers *fakeConsumerClient,
) (*Reconciler, *memoryStore, *memoryStatus) {
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases("octoba")
	store := &memoryStore{}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Stream = stream
	reconciler.Consumers = consumers
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions("controller-test")
	return reconciler, store, status
}

func testConsumerStream(lastSequence uint64, streamSubjects []string) *controllerStream {
	return &controllerStream{
		info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: lastSequence},
			Config: nats.StreamConfig{
				Name:     "octoba",
				Subjects: append([]string(nil), streamSubjects...),
			},
		},
	}
}

func matchingConsumerStatus(cfg *apply.OctobaConfig, epoch string, resume uint64) apply.OctobaConfigStatus {
	patterns := make(subjects.Sequences, len(cfg.Spec.Triggers))
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		patterns[workflow.Name] = make(map[string]uint64, len(workflow.Subjects))
		for _, subject := range workflow.Subjects {
			patterns[workflow.Name][subject] = resume
		}
	}
	return apply.OctobaConfigStatus{
		Epoch:    epoch,
		Consumer: ConsumerName(cfg),
		Resume:   resume,
		Patterns: patterns,
	}
}

type fakeConsumerClient struct {
	consumers map[string]*nats.ConsumerInfo
	events    []string
	infoErr   error
	addErr    error
	deleteErr error
}

func newFakeConsumerClient() *fakeConsumerClient {
	return &fakeConsumerClient{consumers: make(map[string]*nats.ConsumerInfo)}
}

func (f *fakeConsumerClient) ConsumerInfo(
	_, consumer string,
	_ ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	f.events = append(f.events, "info "+consumer)
	if f.infoErr != nil {
		return nil, f.infoErr
	}
	info, ok := f.consumers[consumer]
	if !ok {
		return nil, nats.ErrConsumerNotFound
	}
	copied := *info
	return &copied, nil
}

func (f *fakeConsumerClient) AddConsumer(
	_ string,
	config *nats.ConsumerConfig,
	_ ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	f.events = append(f.events, "add "+config.Name)
	if f.addErr != nil {
		return nil, f.addErr
	}
	stored := *config
	stored.FilterSubjects = append([]string(nil), config.FilterSubjects...)
	info := &nats.ConsumerInfo{Name: config.Name, Config: stored}
	f.consumers[config.Name] = info
	return info, nil
}

func (f *fakeConsumerClient) DeleteConsumer(_, consumer string, _ ...nats.JSOpt) error {
	f.events = append(f.events, "delete "+consumer)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.consumers, consumer)
	return nil
}

func (f *fakeConsumerClient) config(name string) *nats.ConsumerConfig {
	info, ok := f.consumers[name]
	if !ok {
		return nil
	}
	config := info.Config
	config.FilterSubjects = append([]string(nil), config.FilterSubjects...)
	return &config
}

func (f *fakeConsumerClient) has(name string) bool {
	_, ok := f.consumers[name]
	return ok
}

func (f *fakeConsumerClient) count(event string) int {
	count := 0
	for _, recorded := range f.events {
		if recorded == event {
			count++
		}
	}
	return count
}

type recordingStatus struct {
	events *[]string
}

func (s *recordingStatus) UpdateStatus(_ context.Context, _ *apply.OctobaConfig) error {
	*s.events = append(*s.events, "status")
	return nil
}

type reasonStatus struct {
	reasons []string
}

func (s *reasonStatus) UpdateStatus(_ context.Context, cfg *apply.OctobaConfig) error {
	condition, _ := ReadyCondition(cfg)
	s.reasons = append(s.reasons, condition.Reason)
	return nil
}
