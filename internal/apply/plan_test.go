package apply

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildPlanCreatesResourcesInOrder(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
    out:
      - orders.reviewed
    deadLetter:
      subject: orders.failed
      attempts: 3
`)
	rendered := renderApplyConfigResources(t, cfg)

	plan, err := BuildPlan(renderTestIdentity(), []*ConfigResources{rendered}, ExistingResources{})
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	if len(plan.Operations) == 0 {
		t.Fatal("BuildPlan() returned no operations")
	}
	stream := plan.Operations[0]
	if stream.Action != ActionAddStreamSubjects || stream.Resource.Kind != StreamKind {
		t.Fatalf("first operation = %+v, want the stream subjects", stream)
	}
	wantSubjects := StreamSubjects(&config.Set{Configs: []*config.Config{cfg}})
	if !reflect.DeepEqual(stream.Subjects, wantSubjects) {
		t.Errorf("stream subjects = %v, want %v", stream.Subjects, wantSubjects)
	}

	dispatcherIndex := -1
	for index, operation := range plan.Operations {
		if operation.Resource.Labels[ComponentLabel] == DispatcherComponent {
			dispatcherIndex = index
			if operation.Action != ActionCreate {
				t.Errorf("dispatcher action = %q, want create", operation.Action)
			}
		}
	}
	if dispatcherIndex < 0 {
		t.Fatal("plan has no dispatcher ConfigMap")
	}

	wantWorkflowKinds := []string{WorkflowTemplateKind, ConfigMapKind}
	var workflowKinds []string
	for _, operation := range plan.Operations[1:dispatcherIndex] {
		if operation.Action != ActionCreate {
			t.Errorf("workflow resource %s/%s action = %q, want create", operation.Resource.Kind, operation.Resource.Name, operation.Action)
		}
		if operation.Resource.Labels[ComponentLabel] == DispatcherComponent {
			t.Errorf("dispatcher ConfigMap appears before workflow resources")
		}
		workflowKinds = append(workflowKinds, operation.Resource.Kind)
	}
	if !reflect.DeepEqual(workflowKinds, wantWorkflowKinds) {
		t.Errorf("workflow resource kinds = %v, want %v", workflowKinds, wantWorkflowKinds)
	}
	for _, operation := range plan.Operations {
		if operation.Resource.Kind == RoleBindingKind || operation.Resource.Kind == SecretKind {
			t.Errorf("plan contains %s %q, want no per-repo RoleBindings or Secrets", operation.Resource.Kind, operation.Resource.Name)
		}
	}

	for _, operation := range plan.Operations[dispatcherIndex+1:] {
		if operation.Action != ActionDelete {
			t.Errorf("operation after dispatcher = %+v, want only deletions", operation)
		}
	}
}

func TestBuildPlanUpdatesOwnedResources(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	rendered := renderApplyConfigResources(t, cfg)
	existing := existingApplyResources(rendered)

	plan, err := BuildPlan(renderTestIdentity(), []*ConfigResources{rendered}, existing)
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	if got := plan.Operations[0].Action; got != ActionAddStreamSubjects {
		t.Errorf("first action = %q, want stream subjects", got)
	}
	for _, operation := range plan.Operations[1:] {
		if operation.Action != ActionUpdate {
			t.Errorf("%s %s action = %q, want update", operation.Resource.Kind, operation.Resource.Name, operation.Action)
		}
	}
}

func TestBuildPlanRejectsNameConflicts(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	rendered := renderApplyConfigResources(t, cfg)
	desired := rendered.Workflows.WorkConfigMaps[0]

	tests := []struct {
		name   string
		mutate func(map[string]string)
		label  string
	}{
		{
			name:   "different part-of",
			mutate: func(labels map[string]string) { labels[PartOfLabel] = "other-repo" },
			label:  PartOfLabel,
		},
		{
			name:   "different instance",
			mutate: func(labels map[string]string) { labels[InstanceLabel] = "billing" },
			label:  InstanceLabel,
		},
		{
			name:   "missing part-of",
			mutate: func(labels map[string]string) { delete(labels, PartOfLabel) },
			label:  PartOfLabel,
		},
		{
			name:   "missing instance",
			mutate: func(labels map[string]string) { delete(labels, InstanceLabel) },
			label:  InstanceLabel,
		},
		{
			name:   "missing managed-by",
			mutate: func(labels map[string]string) { delete(labels, ManagedByLabel) },
			label:  ManagedByLabel,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existingConfigMap := desired.DeepCopy()
			existingConfigMap.Labels = copyLabels(desired.Labels)
			tt.mutate(existingConfigMap.Labels)
			existing := ExistingResources{ConfigMaps: []*corev1.ConfigMap{existingConfigMap}}
			before := existingConfigMap.DeepCopy()

			plan, err := BuildPlan(renderTestIdentity(), []*ConfigResources{rendered}, existing)

			if err == nil {
				t.Fatal("BuildPlan() error = nil, want a name conflict")
			}
			for _, part := range []string{ConfigMapKind, desired.Name, tt.label} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
			if plan != nil {
				t.Errorf("BuildPlan() = %+v, want no plan", plan)
			}
			if !reflect.DeepEqual(existingConfigMap, before) {
				t.Errorf("existing ConfigMap changed: got %+v, want %+v", existingConfigMap, before)
			}
		})
	}
}

func TestBuildPlanPrunesRemovedResources(t *testing.T) {
	oldConfig := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
  orders.removed:
    name: orders-removed
    command: [run]
`)
	oldRendered := renderApplyConfigResources(t, oldConfig)
	newConfig := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	newRendered := renderApplyConfigResources(t, newConfig)

	existing := existingApplyResources(oldRendered)
	existing.ConfigMaps = append(existing.ConfigMaps,
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      "orders-unmanaged",
			Namespace: "orders",
			Labels: map[string]string{
				PartOfLabel:   renderTestIdentity().Identifier,
				InstanceLabel: "orders",
			},
		}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      "orders-other-repository",
			Namespace: "orders",
			Labels: map[string]string{
				ManagedByLabel: managedByValue,
				PartOfLabel:    "other-repo",
				InstanceLabel:  "orders",
			},
		}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      "orders-other-config",
			Namespace: "orders",
			Labels: map[string]string{
				ManagedByLabel: managedByValue,
				PartOfLabel:    renderTestIdentity().Identifier,
				InstanceLabel:  "billing",
			},
		}},
	)

	plan, err := BuildPlan(renderTestIdentity(), []*ConfigResources{newRendered}, existing)
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	var deleted []string
	for _, operation := range plan.Operations {
		if operation.Action == ActionDelete {
			deleted = append(deleted, operation.Resource.Kind+"/"+operation.Resource.Name)
		}
	}
	want := []string{
		WorkflowTemplateKind + "/orders-removed",
		ConfigMapKind + "/orders-removed-work",
	}
	if !reflect.DeepEqual(deleted, want) {
		t.Errorf("deleted resources = %v, want %v", deleted, want)
	}

	dispatcherIndex := -1
	deleteIndex := -1
	for index, operation := range plan.Operations {
		if operation.Resource.Labels[ComponentLabel] == DispatcherComponent && operation.Action != ActionDelete {
			dispatcherIndex = index
		}
		if operation.Action == ActionDelete && deleteIndex < 0 {
			deleteIndex = index
		}
	}
	if dispatcherIndex < 0 || deleteIndex < 0 || deleteIndex < dispatcherIndex {
		t.Errorf("plan order = %+v, want the dispatcher before deletions", plan.Operations)
	}
}

func TestBuildPlanDoesNotDeleteManagedRoleBindings(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	rendered := renderApplyConfigResources(t, cfg)
	identity := renderTestIdentity()
	existing := ExistingResources{RoleBindings: []*rbacv1.RoleBinding{
		{ObjectMeta: metav1.ObjectMeta{
			Name:        RenderRoleBindingName(identity.Identifier, cfg.Name),
			Namespace:   cfg.Namespace,
			Labels:      ResourceLabels(identity, cfg.Name),
			Annotations: ResourceAnnotations(identity),
		}},
	}}

	plan, err := BuildPlan(identity, []*ConfigResources{rendered}, existing)
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	for _, operation := range plan.Operations {
		if operation.Resource.Kind == RoleBindingKind {
			t.Errorf("plan contains RoleBinding %q with action %q, want RoleBindings ignored", operation.Resource.Name, operation.Action)
		}
		if operation.Action == ActionDelete {
			t.Errorf("plan deletes %s %q, want no deletions", operation.Resource.Kind, operation.Resource.Name)
		}
	}
}

func TestBuildPlanRejectsMissingInputs(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	rendered := renderApplyConfigResources(t, cfg)

	tests := []struct {
		name     string
		rendered *ConfigResources
		wantErr  string
	}{
		{name: "missing config", rendered: &ConfigResources{}, wantErr: "config"},
		{name: "missing workflows", rendered: &ConfigResources{Config: cfg}, wantErr: "workflow resources"},
		{name: "missing dispatcher", rendered: &ConfigResources{Config: cfg, Workflows: rendered.Workflows}, wantErr: "dispatcher ConfigMap"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := BuildPlan(renderTestIdentity(), []*ConfigResources{tt.rendered}, ExistingResources{})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("BuildPlan() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if plan != nil {
				t.Errorf("BuildPlan() = %+v, want no plan", plan)
			}
		})
	}
}

func TestBuildPlanWithoutConfigs(t *testing.T) {
	plan, err := BuildPlan(renderTestIdentity(), nil, ExistingResources{})
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}
	if len(plan.Operations) != 0 {
		t.Errorf("BuildPlan() operations = %+v, want none", plan.Operations)
	}
}

func renderApplyConfigResources(t *testing.T, cfg *config.Config) *ConfigResources {
	t.Helper()

	workflows, err := RenderWorkflowResources(
		cfg,
		renderTestIdentity(),
		renderTestClusterConfig(),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"}},
	)
	if err != nil {
		t.Fatalf("RenderWorkflowResources() error = %v", err)
	}
	dispatcher, err := RenderDispatcherConfigMap(cfg, renderTestIdentity(), DispatcherState{})
	if err != nil {
		t.Fatalf("RenderDispatcherConfigMap() error = %v", err)
	}
	return &ConfigResources{Config: cfg, Workflows: workflows, Dispatcher: dispatcher}
}

func renderApplyConfigResourcesWithOpenCode(t *testing.T, cfg *config.Config, keys map[string][]byte) *ConfigResources {
	t.Helper()

	rendered := renderApplyConfigResources(t, cfg)
	providers := OpenCodeProviders(cfg)
	if len(providers) == 0 {
		return rendered
	}
	resolved, err := ResolveOpenCodeKeys(providers, nil, keys)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	secret, err := RenderOpenCodeSecret(cfg, renderTestIdentity(), resolved)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}
	rendered.OpenCodeSecret = secret
	return rendered
}

func existingApplyResources(rendered ...*ConfigResources) ExistingResources {
	var existing ExistingResources
	for _, item := range rendered {
		existing.WorkflowTemplates = append(existing.WorkflowTemplates, item.Workflows.WorkflowTemplates...)
		existing.ConfigMaps = append(existing.ConfigMaps, item.Workflows.WorkConfigMaps...)
		existing.ConfigMaps = append(existing.ConfigMaps, item.Dispatcher)
		existing.RoleBindings = append(existing.RoleBindings, item.Workflows.RoleBindings...)
		existing.Secrets = append(existing.Secrets, item.Workflows.Secrets...)
		if item.OpenCodeSecret != nil {
			existing.Secrets = append(existing.Secrets, item.OpenCodeSecret)
		}
	}
	return existing
}

func copyLabels(labels map[string]string) map[string]string {
	copied := make(map[string]string, len(labels))
	for key, value := range labels {
		copied[key] = value
	}
	return copied
}
