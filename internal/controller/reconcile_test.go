package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/zon/octoba/internal/apply"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildPlanCreatesUpdatesAndPrunesGeneratedResources(t *testing.T) {
	cfg := testConfig()
	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	existing := apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{
			testOwnedTemplate(cfg, "orders-created", "old-image"),
			testOwnedTemplate(cfg, "orders-old", "old-image"),
		},
		ConfigMaps: []*corev1.ConfigMap{
			testOwnedWorkConfigMap(cfg, "orders-manual-work"),
			testOwnedWorkConfigMap(cfg, "orders-old-work"),
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "cluster",
					Namespace: "octoba",
					Labels:    map[string]string{"app.kubernetes.io/managed-by": "Helm"},
				},
			},
			testOwnedConfigMap(cfg, "orders-unrelated", "other"),
		},
	}

	plan, err := BuildPlan(cfg, rendered, existing)
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	want := map[string]Action{
		"WorkflowTemplate/orders-created": ActionUpdate,
		"WorkflowTemplate/orders-manual":  ActionCreate,
		"ConfigMap/orders-created-work":   ActionCreate,
		"ConfigMap/orders-manual-work":    ActionUpdate,
		"WorkflowTemplate/orders-old":     ActionDelete,
		"ConfigMap/orders-old-work":       ActionDelete,
	}
	if len(plan.Operations) != len(want) {
		t.Fatalf("operations = %d, want %d: %+v", len(plan.Operations), len(want), plan.Operations)
	}
	for _, operation := range plan.Operations {
		key := operation.Resource.Kind + "/" + operation.Resource.Name
		expected, ok := want[key]
		if !ok {
			t.Errorf("unexpected operation %s %s", operation.Action, key)
			continue
		}
		if operation.Action != expected {
			t.Errorf("%s action = %q, want %q", key, operation.Action, expected)
		}
	}

	for _, operation := range plan.Operations {
		if operation.Resource.Name == "orders-unrelated" {
			t.Error("plan pruned a ConfigMap with another component")
		}
		if operation.Resource.Name == "cluster" {
			t.Error("plan pruned a resource outside the config")
		}
	}
}

func TestBuildPlanCreatesUpdatesAndPrunesCronWorkflows(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"run"},
	}}
	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	existing := apply.ExistingResources{
		CronWorkflows: []*apply.CronWorkflow{
			testOwnedCronWorkflow(cfg, "weekday-report", "0 8 * * *"),
			testOwnedCronWorkflow(cfg, "orders-old-schedule", "0 7 * * *"),
		},
	}

	plan, err := BuildPlan(cfg, rendered, existing)
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	want := map[string]Action{
		"CronWorkflow/weekday-report":      ActionUpdate,
		"CronWorkflow/orders-old-schedule": ActionDelete,
	}
	got := make(map[string]Action)
	for _, operation := range plan.Operations {
		key := operation.Resource.Kind + "/" + operation.Resource.Name
		if _, ok := want[key]; ok {
			got[key] = operation.Action
		}
	}
	for key, action := range want {
		if got[key] != action {
			t.Errorf("%s action = %q, want %q", key, got[key], action)
		}
	}
}

func TestReconcileCreatesCronWorkflow(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	found := false
	for _, resource := range store.creates {
		if resource.Kind != apply.CronWorkflowKind || resource.Name != "weekday-report" {
			continue
		}
		found = true
		cronWorkflow, ok := resource.Object.(*apply.CronWorkflow)
		if !ok {
			t.Fatalf("CronWorkflow object = %T", resource.Object)
		}
		if !equalStrings(cronWorkflow.Spec.Schedules, []string{"0 9 * * 1-5"}) {
			t.Errorf("CronWorkflow schedules = %v", cronWorkflow.Spec.Schedules)
		}
	}
	if !found {
		t.Errorf("creates = %+v, want a CronWorkflow", store.creates)
	}
}

func TestBuildPlanRejectsNameConflictBeforeChanges(t *testing.T) {
	cfg := testConfig()
	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	existing := apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "orders-created",
				Namespace: "orders",
				Labels: map[string]string{
					apply.ManagedByLabel: ManagedByValue,
					apply.PartOfLabel:    "github.com/zon/other",
					apply.InstanceLabel:  "config",
				},
				Annotations: map[string]string{apply.RepositoryAnnotation: "github.com/zon/other"},
			},
		}},
	}

	plan, err := BuildPlan(cfg, rendered, existing)
	if err == nil {
		t.Fatal("BuildPlan() error = nil, want a name conflict")
	}
	var conflict *NameConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("BuildPlan() error = %T %v, want NameConflictError", err, err)
	}
	if plan != nil {
		t.Errorf("BuildPlan() plan = %+v, want nil", plan)
	}
}

func TestReconcileExecutesPlan(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{existing: apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{
			testOwnedTemplate(cfg, "orders-created", "old-image"),
			testOwnedTemplate(cfg, "orders-old", "old-image"),
		},
		ConfigMaps: []*corev1.ConfigMap{
			testOwnedWorkConfigMap(cfg, "orders-old-work"),
		},
	}}
	reconciler := &Reconciler{Resources: store, Cluster: testCluster()}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if len(store.creates) != 3 {
		t.Errorf("creates = %d, want 3", len(store.creates))
	}
	if len(store.updates) != 1 {
		t.Errorf("updates = %d, want 1", len(store.updates))
	}
	if len(store.deletes) != 2 {
		t.Errorf("deletes = %d, want 2", len(store.deletes))
	}
	for _, resource := range append(store.creates, store.updates...) {
		if len(resource.Labels) == 0 || resource.Annotations[apply.RepositoryAnnotation] == "" {
			t.Errorf("generated resource %s/%s is missing standard metadata", resource.Kind, resource.Name)
		}
	}
}

func TestReconcileAllContinuesAfterOneConfigFails(t *testing.T) {
	good := testConfig()
	bad := testConfig()
	bad.Name = "bad"
	bad.Namespace = ""
	bad.Spec.Triggers[0].TTL = "not-a-duration"

	store := &memoryStore{}
	reconciler := &Reconciler{Resources: store, Cluster: testCluster()}

	err := reconciler.ReconcileAll(context.Background(), []*apply.OctobaConfig{bad, good})
	if err == nil {
		t.Fatal("ReconcileAll() error = nil, want the invalid config error")
	}
	if len(store.creates) == 0 {
		t.Error("ReconcileAll() stopped before reconciling the valid config")
	}
}

func testOwnedTemplate(cfg *apply.OctobaConfig, name, image string) *apply.WorkflowTemplate {
	return &apply.WorkflowTemplate{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       cfg.Namespace,
			Labels:          ResourceLabels(cfg),
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
		Spec: apply.WorkflowTemplateSpec{
			Templates: []apply.Template{{
				Container: &corev1.Container{Image: image},
			}},
		},
	}
}

func testOwnedCronWorkflow(cfg *apply.OctobaConfig, name, cron string) *apply.CronWorkflow {
	labels := ResourceLabels(cfg)
	labels[apply.ComponentLabel] = apply.ScheduleComponent
	return &apply.CronWorkflow{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       cfg.Namespace,
			Labels:          labels,
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
		Spec: apply.CronWorkflowSpec{Schedules: []string{cron}},
	}
}

func testOwnedWorkConfigMap(cfg *apply.OctobaConfig, name string) *corev1.ConfigMap {
	return testOwnedConfigMap(cfg, name, apply.WorkComponent)
}

func testOwnedConfigMap(cfg *apply.OctobaConfig, name, component string) *corev1.ConfigMap {
	labels := ResourceLabels(cfg)
	labels[apply.ComponentLabel] = component
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       cfg.Namespace,
			Labels:          labels,
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
	}
}

type memoryStore struct {
	existing apply.ExistingResources
	creates  []apply.Resource
	updates  []apply.Resource
	deletes  []apply.Resource
}

func (s *memoryStore) ListExisting(context.Context, []string) (apply.ExistingResources, error) {
	return s.existing, nil
}

func (s *memoryStore) Create(_ context.Context, resource apply.Resource) error {
	s.creates = append(s.creates, resource)
	return nil
}

func (s *memoryStore) Update(_ context.Context, resource apply.Resource) error {
	s.updates = append(s.updates, resource)
	return nil
}

func (s *memoryStore) Delete(_ context.Context, resource apply.Resource) error {
	s.deletes = append(s.deletes, resource)
	return nil
}
