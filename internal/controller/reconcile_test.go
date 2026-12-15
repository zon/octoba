package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/zon/octoba/internal/apply"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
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

	plan, err := BuildPlan(cfg, rendered, existing, nil)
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

	cronWorkflows := []*apply.CronWorkflow{
		testOwnedCronWorkflow(cfg, "weekday-report", "0 8 * * *"),
		testOwnedCronWorkflow(cfg, "orders-old-schedule", "0 7 * * *"),
	}

	plan, err := BuildPlan(cfg, rendered, apply.ExistingResources{}, cronWorkflows)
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

func TestReconcileOrdersCronWorkflowAfterItsReferences(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	store := newLifecycleStore()
	reconciler := testReconciler(store, testSecrets(cfg), &memoryStatus{})
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertOperationOrder(t, store.creates, []string{
		apply.WorkflowTemplateKind + "/weekday-report",
		apply.ConfigMapKind + "/weekday-report-work",
		apply.CronWorkflowKind + "/weekday-report",
	})

	store.updates = nil
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	assertOperationOrder(t, store.updates, []string{
		apply.WorkflowTemplateKind + "/weekday-report",
		apply.ConfigMapKind + "/weekday-report-work",
		apply.CronWorkflowKind + "/weekday-report",
	})

	cfg.Spec.Schedule = nil
	cfg.Spec.Triggers = testConfig().Spec.Triggers
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("third Reconcile() error = %v", err)
	}
	assertOperationOrder(t, store.deletes, []string{
		apply.CronWorkflowKind + "/weekday-report",
		apply.ConfigMapKind + "/weekday-report-work",
		apply.WorkflowTemplateKind + "/weekday-report",
	})
}

func assertOperationOrder(t *testing.T, operations []apply.Resource, want []string) {
	t.Helper()

	got := make([]string, 0, len(operations))
	for _, operation := range operations {
		got = append(got, operation.Kind+"/"+operation.Name)
	}
	if !equalStrings(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
}

func TestReconcileUpdatesCronWorkflow(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	store := newLifecycleStore()
	store.cronWorkflows["weekday-report"] = testOwnedCronWorkflow(cfg, "weekday-report", "0 8 * * *")
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	updated := store.cronWorkflows["weekday-report"]
	if updated == nil || !equalStrings(updated.Spec.Schedules, []string{"0 9 * * 1-5"}) {
		t.Errorf("CronWorkflow schedules = %+v, want the new cron expression", updated)
	}
	if !hasOperation(store.updates, apply.CronWorkflowKind, "weekday-report") {
		t.Errorf("updates = %+v, want the CronWorkflow", store.updates)
	}
}

func TestReconcileDeletesCronWorkflowAfterScheduleIsRemoved(t *testing.T) {
	cfg := testConfig()
	store := newLifecycleStore()
	store.cronWorkflows["weekday-report"] = testOwnedCronWorkflow(cfg, "weekday-report", "0 9 * * 1-5")
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if _, ok := store.cronWorkflows["weekday-report"]; ok {
		t.Error("CronWorkflow was not deleted after its schedule left the spec")
	}
	if !hasOperation(store.deletes, apply.CronWorkflowKind, "weekday-report") {
		t.Errorf("deletes = %+v, want the CronWorkflow", store.deletes)
	}
}

func TestReconcileDeletesScheduleResourcesAndKeepsTriggerResources(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"run"},
	}}
	store := newLifecycleStore()
	reconciler := testReconciler(store, testSecrets(cfg), &memoryStatus{})
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	if _, ok := store.cronWorkflows["weekday-report"]; !ok {
		t.Fatal("CronWorkflow was not created")
	}
	if _, ok := store.templates["weekday-report"]; !ok {
		t.Fatal("schedule WorkflowTemplate was not created")
	}
	if _, ok := store.configMaps["weekday-report-work"]; !ok {
		t.Fatal("schedule work ConfigMap was not created")
	}

	cfg.Spec.Schedule = nil
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	if _, ok := store.cronWorkflows["weekday-report"]; ok {
		t.Error("CronWorkflow was not deleted after its schedule left the spec")
	}
	if _, ok := store.templates["weekday-report"]; ok {
		t.Error("schedule WorkflowTemplate was not deleted after its schedule left the spec")
	}
	if _, ok := store.configMaps["weekday-report-work"]; ok {
		t.Error("schedule work ConfigMap was not deleted after its schedule left the spec")
	}
	if !hasOperation(store.deletes, apply.CronWorkflowKind, "weekday-report") {
		t.Errorf("deletes = %+v, want the CronWorkflow", store.deletes)
	}
	if _, ok := store.templates["orders-created"]; !ok {
		t.Error("trigger WorkflowTemplate was deleted with the schedule")
	}
	if _, ok := store.configMaps["orders-created-work"]; !ok {
		t.Error("trigger work ConfigMap was deleted with the schedule")
	}
	for _, operation := range store.deletes {
		if operation.Name == "orders-created" || operation.Name == "orders-created-work" {
			t.Errorf("deletes = %+v, want trigger resources kept", operation)
		}
	}
}

func TestReconcileRecreatesCronWorkflowDeletedOutsideOctoba(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	store := newLifecycleStore()
	reconciler := testReconciler(store, testSecrets(cfg), &memoryStatus{})
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	delete(store.cronWorkflows, "weekday-report")

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if _, ok := store.cronWorkflows["weekday-report"]; !ok {
		t.Error("CronWorkflow was not recreated after it was deleted outside Octoba")
	}
}

func TestReconcileReportsCronWorkflowNameConflict(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	conflicting := testOwnedCronWorkflow(cfg, "weekday-report", "0 8 * * *")
	conflicting.Labels[apply.PartOfLabel] = "github.com/zon/other"
	conflicting.Annotations[apply.RepositoryAnnotation] = "github.com/zon/other"
	store := newLifecycleStore()
	store.cronWorkflows["weekday-report"] = conflicting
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
}

func TestReconcileReportsErrorWhenCronWorkflowWriteFails(t *testing.T) {
	writeErr := errors.New("CronWorkflow write failed")
	tests := []struct {
		name    string
		cfg     *apply.OctobaConfig
		prepare func(*lifecycleStore)
		fail    func(*lifecycleStore)
	}{
		{
			name: "create",
			cfg:  testScheduleConfig("weekday-report", "0 9 * * 1-5"),
			fail: func(store *lifecycleStore) { store.cronCreateErr = writeErr },
		},
		{
			name: "update",
			cfg:  testScheduleConfig("weekday-report", "0 9 * * 1-5"),
			prepare: func(store *lifecycleStore) {
				store.cronWorkflows["weekday-report"] = testOwnedCronWorkflow(
					testScheduleConfig("weekday-report", "0 9 * * 1-5"),
					"weekday-report",
					"0 8 * * *",
				)
			},
			fail: func(store *lifecycleStore) { store.cronUpdateErr = writeErr },
		},
		{
			name: "delete",
			cfg:  testConfig(),
			prepare: func(store *lifecycleStore) {
				store.cronWorkflows["weekday-report"] = testOwnedCronWorkflow(
					testConfig(),
					"weekday-report",
					"0 8 * * *",
				)
			},
			fail: func(store *lifecycleStore) { store.cronDeleteErr = writeErr },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newLifecycleStore()
			if tt.prepare != nil {
				tt.prepare(store)
			}
			tt.fail(store)
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(tt.cfg), status).Reconcile(context.Background(), tt.cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want the CronWorkflow write failure")
			}
			assertReady(t, status.last, "False", ReasonError)
			assertMessage(t, status.last, writeErr.Error())
		})
	}
}

func TestReconcileRetriesCronWorkflowWriteOnNextPass(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	store := newLifecycleStore()
	store.cronCreateErr = errors.New("temporary failure")
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err == nil {
		t.Fatal("first Reconcile() error = nil, want a write failure")
	}
	store.cronCreateErr = nil

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if _, ok := store.cronWorkflows["weekday-report"]; !ok {
		t.Error("CronWorkflow was not created after the next reconcile")
	}
}

func TestReconcileReturnsCronWorkflowCRDCheckError(t *testing.T) {
	checkErr := errors.New("forbidden")
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.CRDs = crdCheckerFunc(func(context.Context, string) error {
		return checkErr
	})

	err := reconciler.Reconcile(context.Background(), cfg)
	if !errors.Is(err, checkErr) {
		t.Fatalf("Reconcile() error = %v, want %v", err, checkErr)
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileTreatsMissingCronWorkflowCRDAsAbsent(t *testing.T) {
	cfg := testConfig()
	status := &memoryStatus{}
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), status)
	reconciler.CRDs = crdCheckerFunc(func(context.Context, string) error {
		return apierrors.NewNotFound(
			schema.GroupResource{
				Group:    "apiextensions.k8s.io",
				Resource: "customresourcedefinitions",
			},
			cronWorkflowCRDName,
		)
	})

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
}

type crdCheckerFunc func(context.Context, string) error

func (f crdCheckerFunc) CheckCRD(ctx context.Context, name string) error {
	return f(ctx, name)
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

	plan, err := BuildPlan(cfg, rendered, existing, nil)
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
	reconciler := &Reconciler{
		Resources: store,
		Cluster:   testCluster(),
		Secrets:   &memorySecretReader{secrets: testSecrets(cfg)},
	}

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
	reconciler := &Reconciler{
		Resources: store,
		Cluster:   testCluster(),
		Secrets:   &memorySecretReader{secrets: testSecrets(good)},
	}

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
	existing      apply.ExistingResources
	cronWorkflows []*apply.CronWorkflow
	creates       []apply.Resource
	updates       []apply.Resource
	deletes       []apply.Resource
}

func (s *memoryStore) ListExisting(context.Context, []string) (apply.ExistingResources, error) {
	return s.existing, nil
}

func (s *memoryStore) ListCronWorkflows(context.Context, []string) ([]*apply.CronWorkflow, error) {
	return s.cronWorkflows, nil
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

type lifecycleStore struct {
	templates     map[string]*apply.WorkflowTemplate
	configMaps    map[string]*corev1.ConfigMap
	cronWorkflows map[string]*apply.CronWorkflow
	creates       []apply.Resource
	updates       []apply.Resource
	deletes       []apply.Resource
	cronCreateErr error
	cronUpdateErr error
	cronDeleteErr error
}

func newLifecycleStore() *lifecycleStore {
	return &lifecycleStore{
		templates:     make(map[string]*apply.WorkflowTemplate),
		configMaps:    make(map[string]*corev1.ConfigMap),
		cronWorkflows: make(map[string]*apply.CronWorkflow),
	}
}

func (s *lifecycleStore) ListExisting(context.Context, []string) (apply.ExistingResources, error) {
	var existing apply.ExistingResources
	for _, template := range s.templates {
		existing.WorkflowTemplates = append(existing.WorkflowTemplates, template)
	}
	for _, configMap := range s.configMaps {
		existing.ConfigMaps = append(existing.ConfigMaps, configMap)
	}
	return existing, nil
}

func (s *lifecycleStore) ListCronWorkflows(context.Context, []string) ([]*apply.CronWorkflow, error) {
	cronWorkflows := make([]*apply.CronWorkflow, 0, len(s.cronWorkflows))
	for _, cronWorkflow := range s.cronWorkflows {
		cronWorkflows = append(cronWorkflows, cronWorkflow)
	}
	return cronWorkflows, nil
}

func (s *lifecycleStore) Create(_ context.Context, resource apply.Resource) error {
	s.creates = append(s.creates, resource)
	if resource.Kind == apply.CronWorkflowKind {
		if s.cronCreateErr != nil {
			return s.cronCreateErr
		}
		s.cronWorkflows[resource.Name] = resource.Object.(*apply.CronWorkflow)
		return nil
	}
	s.remember(resource)
	return nil
}

func (s *lifecycleStore) Update(_ context.Context, resource apply.Resource) error {
	s.updates = append(s.updates, resource)
	if resource.Kind == apply.CronWorkflowKind {
		if s.cronUpdateErr != nil {
			return s.cronUpdateErr
		}
		s.cronWorkflows[resource.Name] = resource.Object.(*apply.CronWorkflow)
		return nil
	}
	s.remember(resource)
	return nil
}

func (s *lifecycleStore) Delete(_ context.Context, resource apply.Resource) error {
	s.deletes = append(s.deletes, resource)
	if resource.Kind == apply.CronWorkflowKind {
		if s.cronDeleteErr != nil {
			return s.cronDeleteErr
		}
		delete(s.cronWorkflows, resource.Name)
		return nil
	}
	switch object := resource.Object.(type) {
	case *apply.WorkflowTemplate:
		delete(s.templates, object.Name)
	case *corev1.ConfigMap:
		delete(s.configMaps, object.Name)
	}
	return nil
}

func (s *lifecycleStore) remember(resource apply.Resource) {
	switch object := resource.Object.(type) {
	case *apply.WorkflowTemplate:
		s.templates[object.Name] = object
	case *corev1.ConfigMap:
		s.configMaps[object.Name] = object
	}
}

func hasOperation(operations []apply.Resource, kind, name string) bool {
	for _, operation := range operations {
		if operation.Kind == kind && operation.Name == name {
			return true
		}
	}
	return false
}
