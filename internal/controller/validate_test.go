package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/zon/octoba/internal/apply"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReconcileReportsNamespaceNotAllowed(t *testing.T) {
	cfg := testConfig()
	cluster := testCluster()
	cluster.RepoNamespaces = []string{"other"}
	store := &memoryStore{}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Cluster = cluster

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a namespace problem")
	}
	assertReady(t, status.last, "False", ReasonNamespaceNotAllowed)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileReportsMissingSecrets(t *testing.T) {
	tests := []struct {
		name   string
		remove func(map[string]*corev1.Secret)
	}{
		{
			name: "NATS Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/"+apply.NATSSecretName)
			},
		},
		{
			name: "git key",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets["orders/"+apply.GitSecretName].Data, apply.GitPrivateKey)
			},
		},
		{
			name: "mounted Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/workflow-secret")
			},
		},
		{
			name: "mounted key",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets["orders/workflow-secret"].Data, "key")
			},
		},
		{
			name: "OpenCode Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/orders-opencode")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig()
			secrets := testSecrets(cfg)
			test.remove(secrets)
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, secrets, status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want a missing Secret")
			}
			assertReady(t, status.last, "False", ReasonMissingSecret)
			if len(store.creates) != 0 {
				t.Errorf("creates = %d, want 0", len(store.creates))
			}
		})
	}
}

func TestReconcileReportsInvalidWorkflowNames(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[1].Name = cfg.Spec.Triggers[0].Name
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want duplicate workflow names")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileRejectsEmptyWorkflowLists(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = nil
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want empty workflow lists")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileAcceptsScheduleWithoutTriggers(t *testing.T) {
	cfg := testConfig()
	schedule := cfg.Spec.Triggers[0]
	schedule.Name = "weekday-report"
	schedule.Subjects = nil
	schedule.Cron = "0 9 * * 1-5"
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = []apply.OctobaWorkflow{schedule}
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
}

func TestReconcileReportsInvalidRenderedResourceSize(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[1].Args = []string{string(make([]byte, maxResourceBytes))}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want an oversized resource")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileReportsNameConflictBeforeChanges(t *testing.T) {
	cfg := testConfig()
	existing := &apply.WorkflowTemplate{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "orders-created",
			Namespace: "orders",
			Labels: map[string]string{
				apply.ManagedByLabel: ManagedByValue,
				apply.PartOfLabel:    "github.com/zon/other",
				apply.InstanceLabel:  "config",
			},
			Annotations: map[string]string{
				apply.RepositoryAnnotation: "github.com/zon/other",
			},
		},
	}
	store := &memoryStore{existing: apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{existing},
	}}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a name conflict")
	}
	var conflict *NameConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("Reconcile() error = %T %v, want NameConflictError", err, err)
	}
	assertReady(t, status.last, "False", ReasonNameConflict)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
	if len(existing.Spec.Templates) != 0 {
		t.Error("conflicting WorkflowTemplate was changed")
	}
}

func TestReconcileWritesReadyStatus(t *testing.T) {
	cfg := testConfig()
	cfg.Generation = 7
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
	if status.last.Status.ObservedGeneration != 7 {
		t.Errorf("observedGeneration = %d, want 7", status.last.Status.ObservedGeneration)
	}
	condition, ok := ReadyCondition(status.last)
	if !ok {
		t.Fatal("status has no Ready condition")
	}
	if condition.ObservedGeneration != 7 {
		t.Errorf("condition observedGeneration = %d, want 7", condition.ObservedGeneration)
	}
	if condition.Message != "Applied 2 workflows" {
		t.Errorf("condition message = %q, want the applied workflow count", condition.Message)
	}
	if status.writes != 1 {
		t.Errorf("status writes = %d, want 1", status.writes)
	}
}

func testReconciler(store *memoryStore, secrets map[string]*corev1.Secret, status *memoryStatus) *Reconciler {
	return &Reconciler{
		Resources: store,
		Cluster:   testCluster(),
		Secrets:   &memorySecretReader{secrets: secrets},
		Status:    status,
	}
}

func testSecrets(cfg *apply.OctobaConfig) map[string]*corev1.Secret {
	return map[string]*corev1.Secret{
		"orders/" + apply.NATSSecretName: {
			ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: cfg.Namespace},
		},
		"orders/" + apply.GitSecretName: {
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: cfg.Namespace},
			Data:       map[string][]byte{apply.GitPrivateKey: []byte("key")},
		},
		"orders/shared": {
			ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: cfg.Namespace},
		},
		"orders/workflow-secret": {
			ObjectMeta: metav1.ObjectMeta{Name: "workflow-secret", Namespace: cfg.Namespace},
			Data:       map[string][]byte{"key": []byte("value")},
		},
		"orders/" + cfg.Spec.OpenCodeSecret: {
			ObjectMeta: metav1.ObjectMeta{Name: cfg.Spec.OpenCodeSecret, Namespace: cfg.Namespace},
			Data:       map[string][]byte{apply.OpenCodeConfigKey: []byte("{}")},
		},
	}
}

type memorySecretReader struct {
	secrets map[string]*corev1.Secret
}

func (r *memorySecretReader) GetSecret(
	_ context.Context,
	namespace string,
	name string,
) (*corev1.Secret, error) {
	secret, ok := r.secrets[namespace+"/"+name]
	if !ok {
		return nil, apierrors.NewNotFound(corev1.Resource("secrets"), name)
	}
	return secret.DeepCopy(), nil
}

type memoryStatus struct {
	last   *apply.OctobaConfig
	writes int
}

func (s *memoryStatus) UpdateStatus(_ context.Context, cfg *apply.OctobaConfig) error {
	copied := *cfg
	copied.Status.Conditions = append([]apply.OctobaCondition(nil), cfg.Status.Conditions...)
	s.last = &copied
	s.writes++
	return nil
}

func assertReady(t *testing.T, cfg *apply.OctobaConfig, status, reason string) {
	t.Helper()
	if cfg == nil {
		t.Fatal("controller wrote no status")
	}
	condition, ok := ReadyCondition(cfg)
	if !ok {
		t.Fatal("status has no Ready condition")
	}
	if condition.Status != status || condition.Reason != reason {
		t.Errorf(
			"Ready = %s reason %q, want %s reason %q: %s",
			condition.Status,
			condition.Reason,
			status,
			reason,
			condition.Message,
		)
	}
}
