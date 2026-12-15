package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReconcileAddsFinalizer(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	finalizers := &fakeFinalizerStore{}
	reconciler := &Reconciler{
		Resources:  store,
		Cluster:    testCluster(),
		Secrets:    &memorySecretReader{secrets: testSecrets(cfg)},
		Finalizers: finalizers,
	}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if got := finalizers.added; got != Finalizer {
		t.Errorf("added finalizer = %q, want %q", got, Finalizer)
	}
	if !apply.HasFinalizer(cfg, Finalizer) {
		t.Errorf("finalizers = %v, want %q", cfg.Finalizers, Finalizer)
	}
}

func TestReconcileFinalizesWithoutChangingGeneratedResources(t *testing.T) {
	cfg := testConfig()
	deletion := metav1.Now()
	cfg.DeletionTimestamp = &deletion
	cfg.Finalizers = []string{Finalizer}
	cfg.Status.Consumer = ConsumerName(cfg)

	store := &memoryStore{
		existing: apply.ExistingResources{
			WorkflowTemplates: []*apply.WorkflowTemplate{testOwnedTemplate(cfg, "orders-created", "image")},
		},
		cronWorkflows: []*apply.CronWorkflow{
			testOwnedCronWorkflow(cfg, "weekday-report", "0 9 * * 1-5"),
		},
	}
	consumers := newFakeConsumerClient()
	consumers.consumers[ConsumerName(cfg)] = &nats.ConsumerInfo{Name: ConsumerName(cfg)}
	finalizers := &fakeFinalizerStore{}
	reconciler := &Reconciler{
		Resources:  store,
		Cluster:    testCluster(),
		Consumers:  consumers,
		Finalizers: finalizers,
	}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if consumers.count("delete "+ConsumerName(cfg)) == 0 {
		t.Errorf("consumer events = %v, want the consumer deleted", consumers.events)
	}
	if got := finalizers.removed; got != Finalizer {
		t.Errorf("removed finalizer = %q, want %q", got, Finalizer)
	}
	if apply.HasFinalizer(cfg, Finalizer) {
		t.Errorf("finalizers = %v, want %q removed", cfg.Finalizers, Finalizer)
	}
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf(
			"resource operations = %d, want generated resources left to garbage collection",
			len(store.creates)+len(store.updates)+len(store.deletes),
		)
	}
}

func TestReconcileFinalizesDeletedConfigWithoutFinalizerAsNoop(t *testing.T) {
	cfg := testConfig()
	deletion := metav1.Now()
	cfg.DeletionTimestamp = &deletion
	cfg.Status.Consumer = ConsumerName(cfg)

	consumers := newFakeConsumerClient()
	consumers.consumers[ConsumerName(cfg)] = &nats.ConsumerInfo{Name: ConsumerName(cfg)}
	finalizers := &fakeFinalizerStore{}
	reconciler := &Reconciler{
		Resources:  &memoryStore{},
		Cluster:    testCluster(),
		Consumers:  consumers,
		Finalizers: finalizers,
	}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if finalizers.removed != "" {
		t.Errorf("removed finalizer = %q, want none", finalizers.removed)
	}
	if consumers.count("delete "+ConsumerName(cfg)) != 0 {
		t.Errorf("consumer events = %v, want no delete", consumers.events)
	}
}

func TestReconcileKeepsFinalizerWhenConsumerDeleteFails(t *testing.T) {
	cfg := testConfig()
	deletion := metav1.Now()
	cfg.DeletionTimestamp = &deletion
	cfg.Finalizers = []string{Finalizer}

	consumers := newFakeConsumerClient()
	consumers.deleteErr = errors.New("nats unavailable")
	finalizers := &fakeFinalizerStore{}
	reconciler := &Reconciler{
		Resources:  &memoryStore{},
		Cluster:    testCluster(),
		Consumers:  consumers,
		Finalizers: finalizers,
	}

	if err := reconciler.Reconcile(context.Background(), cfg); err == nil {
		t.Fatal("Reconcile() error = nil, want the consumer failure")
	}
	if finalizers.removed != "" {
		t.Errorf("removed finalizer = %q, want it kept", finalizers.removed)
	}
	if !apply.HasFinalizer(cfg, Finalizer) {
		t.Errorf("finalizers = %v, want %q kept", cfg.Finalizers, Finalizer)
	}
}

type fakeFinalizerStore struct {
	added     string
	removed   string
	addErr    error
	removeErr error
}

func (f *fakeFinalizerStore) AddFinalizer(
	_ context.Context,
	cfg *apply.OctobaConfig,
	finalizer string,
) error {
	if f.addErr != nil {
		return f.addErr
	}
	f.added = finalizer
	addFinalizerInMemory(cfg, finalizer)
	return nil
}

func (f *fakeFinalizerStore) RemoveFinalizer(
	_ context.Context,
	cfg *apply.OctobaConfig,
	finalizer string,
) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removed = finalizer
	removeFinalizerInMemory(cfg, finalizer)
	return nil
}
