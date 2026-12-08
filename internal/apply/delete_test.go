package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRenderConsumerAndStateNames(t *testing.T) {
	consumer := RenderConsumerName("zon-orders-1a2b3c4d", "orders")
	state := RenderStateConfigMapName("zon-orders-1a2b3c4d", "orders")

	if !strings.HasPrefix(consumer, ConsumerPrefix) {
		t.Errorf("consumer name = %q, want prefix %q", consumer, ConsumerPrefix)
	}
	if consumer != RenderConsumerName("zon-orders-1a2b3c4d", "orders") {
		t.Errorf("consumer name is not deterministic: %q", consumer)
	}
	if consumer == RenderConsumerName("zon-orders-1a2b3c4d", "billing") {
		t.Errorf("two config files produced the same consumer name %q", consumer)
	}
	if state != consumer+stateConfigMapSuffix {
		t.Errorf("state name = %q, want %q", state, consumer+stateConfigMapSuffix)
	}
	if len(consumer) > maxNameLength || len(state) > maxNameLength {
		t.Errorf("names are too long: consumer %q, state %q", consumer, state)
	}
}

func TestBuildDeletePlanOrdersEveryResourceType(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	billing := deleteTestConfig(t, "billing", "billing")
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: "flows"}
	existing := deleteTestExisting(identity, orders, billing)

	plan, err := BuildDeletePlan(DeleteInputs{Set: set, Identity: identity}, existing)
	if err != nil {
		t.Fatalf("BuildDeletePlan() error = %v", err)
	}

	wantActions := []DeleteAction{
		ActionDeleteDispatcher,
		ActionDeleteDispatcher,
		ActionDeleteState,
		ActionDeleteState,
		ActionDeleteConsumer,
		ActionDeleteConsumer,
		ActionDeleteResource,
		ActionDeleteResource,
		ActionDeleteResource,
		ActionDeleteResource,
	}
	if len(plan.Operations) != len(wantActions) {
		t.Fatalf("operations = %v, want %d", deletePlanCalls(plan), len(wantActions))
	}
	for index, want := range wantActions {
		if got := plan.Operations[index].Action; got != want {
			t.Errorf("operation %d action = %q, want %q; plan %v", index, got, want, deletePlanCalls(plan))
		}
	}
	for _, operation := range plan.Operations {
		if operation.Resource.Kind == RoleBindingKind || operation.Resource.Kind == SecretKind {
			t.Errorf("plan deletes chart access resource %s %q", operation.Resource.Kind, operation.Resource.Name)
		}
	}

	calls := deletePlanCalls(plan)
	for _, want := range []string{
		"dispatcher/" + RenderDispatcherConfigMapName(identity.Identifier, "orders"),
		"dispatcher/" + RenderDispatcherConfigMapName(identity.Identifier, "billing"),
		"state/" + RenderStateConfigMapName(identity.Identifier, "orders"),
		"state/" + RenderStateConfigMapName(identity.Identifier, "billing"),
	} {
		if !containsString(calls, want) {
			t.Errorf("plan %v does not contain %q", calls, want)
		}
	}
	for _, unwanted := range []string{"shared", "source", "unmanaged"} {
		if containsString(calls, unwanted) {
			t.Errorf("plan deletes %q: %v", unwanted, calls)
		}
	}
}

func TestBuildDeletePlanSelectsOneConfig(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	billing := deleteTestConfig(t, "billing", "billing")
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: "flows"}
	existing := deleteTestExisting(identity, orders, billing)

	plan, err := BuildDeletePlan(DeleteInputs{Set: set, Identity: identity, Config: "orders"}, existing)
	if err != nil {
		t.Fatalf("BuildDeletePlan() error = %v", err)
	}

	for _, operation := range plan.Operations {
		if operation.Action == ActionDeleteConsumer {
			if operation.Consumer != RenderConsumerName(identity.Identifier, "orders") {
				t.Errorf("deleted consumer = %q, want the orders consumer", operation.Consumer)
			}
			continue
		}
		if operation.Resource.Kind == RoleBindingKind || operation.Resource.Kind == SecretKind {
			t.Errorf("delete plan includes chart access resource %s %q", operation.Resource.Kind, operation.Resource.Name)
		}
		if got := operation.Resource.Labels[InstanceLabel]; got != "" && got != "orders" {
			t.Errorf("delete plan includes config %q: %v", got, deletePlanCalls(plan))
		}
		if operation.Resource.Name == RenderDispatcherConfigMapName(identity.Identifier, "billing") ||
			operation.Resource.Name == RenderStateConfigMapName(identity.Identifier, "billing") ||
			operation.Resource.Name == "billing-work" {
			t.Errorf("delete plan includes billing resource %q", operation.Resource.Name)
		}
	}
	if len(plan.Operations) != 5 {
		t.Errorf("operations = %v, want 5 for one config", deletePlanCalls(plan))
	}
}

func TestDeleteConfigSetIsIdempotent(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	set := &config.Set{Configs: []*config.Config{orders}, OctobaNamespace: "flows"}
	store := newMemoryResourceStore()
	seedDeleteStore(t, store, identity, orders)
	consumers := &fakeConsumerClient{missing: true}
	runtime := DeleteRuntime{Resources: store, Consumers: consumers, Stream: "octoba"}

	for run := 1; run <= 2; run++ {
		if err := DeleteConfigSet(context.Background(), DeleteInputs{Set: set, Identity: identity}, runtime); err != nil {
			t.Fatalf("DeleteConfigSet() run %d error = %v", run, err)
		}
	}

	if len(consumers.deleted) != 2 {
		t.Errorf("deleted consumers = %v, want one per run", consumers.deleted)
	}
	for _, key := range []resourceKey{
		{kind: ConfigMapKind, namespace: "flows", name: "shared"},
		{kind: SecretKind, namespace: "flows", name: "source"},
		{kind: ConfigMapKind, namespace: "orders", name: "unmanaged"},
		{kind: RoleBindingKind, namespace: "orders", name: bootstrap.RoleBindingName},
		{kind: RoleBindingKind, namespace: "orders", name: bootstrap.WorkflowClusterRoleName},
		{kind: SecretKind, namespace: "orders", name: NATSSecretName},
	} {
		if _, ok := store.objects[key]; !ok {
			t.Errorf("%s/%s was deleted, want it kept", key.kind, key.name)
		}
	}
	if len(store.objects) != 6 {
		t.Errorf("remaining objects = %v, want shared, source, unmanaged, and chart access resources", store.calls)
	}
}

func TestDeleteConfigSetLeavesGitSecrets(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	set := &config.Set{Configs: []*config.Config{orders}, OctobaNamespace: "flows"}
	store := newMemoryResourceStore()
	seedDeleteStore(t, store, identity, orders)
	gitSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      GitSecretName,
			Namespace: orders.Namespace,
			Labels:    ResourceLabels(identity, orders.Name),
		},
		Type: corev1.SecretTypeSSHAuth,
		Data: map[string][]byte{GitPrivateKey: []byte("key")},
	}
	store.addSecret(gitSecret)
	consumers := &fakeConsumerClient{missing: true}
	runtime := DeleteRuntime{Resources: store, Consumers: consumers, Stream: "octoba"}

	if err := DeleteConfigSet(context.Background(), DeleteInputs{Set: set, Identity: identity}, runtime); err != nil {
		t.Fatalf("DeleteConfigSet() error = %v", err)
	}

	key := secretResource(gitSecret).key()
	if _, ok := store.objects[key]; !ok {
		t.Errorf("git Secret in namespace %q was deleted", orders.Namespace)
	}
	for _, call := range store.calls {
		if call == "delete/"+SecretKind+"/"+GitSecretName {
			t.Errorf("delete removed the git Secret: %s", call)
		}
	}
}

func TestBuildDeletePlanDeletesOpenCodeSecret(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	set := &config.Set{Configs: []*config.Config{orders}, OctobaNamespace: "flows"}
	existing := deleteTestExisting(identity, orders)
	secret := deleteTestOpenCodeSecret(identity, orders)
	existing.Secrets = append(existing.Secrets, secret)

	plan, err := BuildDeletePlan(DeleteInputs{Set: set, Identity: identity}, existing)
	if err != nil {
		t.Fatalf("BuildDeletePlan() error = %v", err)
	}

	secretIndex := -1
	lastSetupIndex := -1
	for index, operation := range plan.Operations {
		if operation.Resource.Kind == SecretKind && operation.Resource.Name == secret.Name {
			secretIndex = index
		}
		if operation.Action != ActionDeleteResource {
			lastSetupIndex = index
		}
	}
	if secretIndex < 0 {
		t.Fatalf("plan does not delete the OpenCode Secret: %v", deletePlanCalls(plan))
	}
	if secretIndex < lastSetupIndex {
		t.Errorf("OpenCode Secret delete at %d happens before setup operations end at %d", secretIndex, lastSetupIndex)
	}
}

func TestDeleteConfigSetDeletesOpenCodeSecret(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	set := &config.Set{Configs: []*config.Config{orders}, OctobaNamespace: "flows"}
	store := newMemoryResourceStore()
	seedDeleteStore(t, store, identity, orders)
	secret := deleteTestOpenCodeSecret(identity, orders)
	store.addSecret(secret)
	consumers := &fakeConsumerClient{missing: true}
	runtime := DeleteRuntime{Resources: store, Consumers: consumers, Stream: "octoba"}

	if err := DeleteConfigSet(context.Background(), DeleteInputs{Set: set, Identity: identity}, runtime); err != nil {
		t.Fatalf("DeleteConfigSet() error = %v", err)
	}

	if _, ok := store.objects[secretResource(secret).key()]; ok {
		t.Errorf("OpenCode Secret %q was not deleted", secret.Name)
	}
	if !containsString(store.calls, "delete/"+SecretKind+"/"+secret.Name) {
		t.Errorf("calls = %v, want an OpenCode Secret delete", store.calls)
	}
}

func deleteTestOpenCodeSecret(identity repository.Identity, cfg *config.Config) *corev1.Secret {
	secret := openCodeTestSecret(cfg.Namespace, map[string]string{"anthropic": "key"})
	secret.Name = RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
	secret.Labels = ResourceLabels(identity, cfg.Name)
	secret.Labels[ComponentLabel] = OpenCodeComponent
	secret.Annotations = ResourceAnnotations(identity)
	return secret
}

func TestBuildDeletePlanLeavesAccessResources(t *testing.T) {
	identity := renderTestIdentity()
	orders := deleteTestConfig(t, "orders", "orders")
	set := &config.Set{Configs: []*config.Config{orders}, OctobaNamespace: "flows"}
	existing := ExistingResources{
		RoleBindings: []*rbacv1.RoleBinding{
			{ObjectMeta: metav1.ObjectMeta{Name: bootstrap.RoleBindingName, Namespace: "orders", Labels: chartAccessLabels()}},
			{ObjectMeta: metav1.ObjectMeta{Name: bootstrap.WorkflowClusterRoleName, Namespace: "orders", Labels: chartAccessLabels()}},
			{ObjectMeta: metav1.ObjectMeta{
				Name:      RenderRoleBindingName(identity.Identifier, orders.Name),
				Namespace: "orders",
				Labels:    ResourceLabels(identity, orders.Name),
			}},
		},
		Secrets: []*corev1.Secret{
			{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: "orders", Labels: chartAccessLabels()}},
			{ObjectMeta: metav1.ObjectMeta{
				Name:      RenderSecretCopyName(identity.Identifier, orders.Name),
				Namespace: "orders",
				Labels:    ResourceLabels(identity, orders.Name),
			}},
		},
	}

	plan, err := BuildDeletePlan(DeleteInputs{Set: set, Identity: identity}, existing)
	if err != nil {
		t.Fatalf("BuildDeletePlan() error = %v", err)
	}

	for _, operation := range plan.Operations {
		if operation.Resource.Kind == RoleBindingKind || operation.Resource.Kind == SecretKind {
			t.Errorf("plan deletes access resource %s %q", operation.Resource.Kind, operation.Resource.Name)
		}
	}
}

func TestDeleteExecutorReportsConsumerFailure(t *testing.T) {
	plan := &DeletePlan{Operations: []DeleteOperation{{
		Action:   ActionDeleteConsumer,
		Consumer: "octoba-deadbeef",
	}}}
	executor := &DeleteExecutor{
		Consumers: &fakeConsumerClient{err: errors.New("permission denied")},
		Stream:    "octoba",
	}

	err := executor.Execute(context.Background(), plan)

	if err == nil || !strings.Contains(err.Error(), "octoba-deadbeef") {
		t.Fatalf("Execute() error = %v, want it to name the consumer", err)
	}
}

func deleteTestConfig(t *testing.T, name, namespace string) *config.Config {
	t.Helper()
	return renderTestConfig(t, name, `
namespace: `+namespace+`
octobaNamespace: flows
image:
  repository: ghcr.io/zon/work
workflows:
  `+name+`.created:
    command: [run]
`)
}

func deleteTestExisting(identity repository.Identity, configs ...*config.Config) ExistingResources {
	existing := ExistingResources{}
	existing.ConfigMaps = append(existing.ConfigMaps,
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      "shared",
			Namespace: "flows",
			Labels:    map[string]string{ComponentLabel: "common"},
		}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      "unmanaged",
			Namespace: "orders",
			Labels:    map[string]string{PartOfLabel: identity.Identifier, InstanceLabel: "orders"},
		}},
	)
	existing.Secrets = append(existing.Secrets, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      "source",
		Namespace: "flows",
	}})

	for _, cfg := range configs {
		labels := ResourceLabels(identity, cfg.Name)
		existing.ConfigMaps = append(existing.ConfigMaps,
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:      RenderDispatcherConfigMapName(identity.Identifier, cfg.Name),
				Namespace: "flows",
				Labels:    dispatcherLabels(identity, cfg.Name),
			}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:      RenderStateConfigMapName(identity.Identifier, cfg.Name),
				Namespace: "flows",
				Labels:    stateLabels(identity, cfg.Name),
				Annotations: map[string]string{
					RepositoryAnnotation: identity.Annotation,
				},
			}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:      cfg.Workflows[cfg.Name+".created"].Name + "-work",
				Namespace: cfg.Namespace,
				Labels:    workLabels(labels),
			}},
		)
		existing.WorkflowTemplates = append(existing.WorkflowTemplates, &WorkflowTemplate{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cfg.Workflows[cfg.Name+".created"].Name,
				Namespace: cfg.Namespace,
				Labels:    labels,
			},
		})
		existing.RoleBindings = append(existing.RoleBindings,
			&rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bootstrap.RoleBindingName,
					Namespace: cfg.Namespace,
					Labels:    chartAccessLabels(),
				},
			},
			&rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bootstrap.WorkflowClusterRoleName,
					Namespace: cfg.Namespace,
					Labels:    chartAccessLabels(),
				},
			},
		)
		existing.Secrets = append(existing.Secrets, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      NATSSecretName,
				Namespace: cfg.Namespace,
				Labels:    chartAccessLabels(),
			},
		})
	}
	return existing
}

func seedDeleteStore(t *testing.T, store *memoryResourceStore, identity repository.Identity, configs ...*config.Config) {
	t.Helper()
	existing := deleteTestExisting(identity, configs...)
	store.objects = make(map[resourceKey]Resource)
	for _, configMap := range existing.ConfigMaps {
		store.objects[configMapResource(configMap).key()] = configMapResource(configMap)
	}
	for _, template := range existing.WorkflowTemplates {
		resource := Resource{
			APIVersion: WorkflowTemplateAPIVersion,
			Kind:       WorkflowTemplateKind,
			Namespace:  template.Namespace,
			Name:       template.Name,
			Labels:     template.Labels,
			Object:     template,
		}
		store.objects[resource.key()] = resource
	}
	for _, roleBinding := range existing.RoleBindings {
		store.objects[roleBindingResource(roleBinding).key()] = roleBindingResource(roleBinding)
	}
	for _, secret := range existing.Secrets {
		store.objects[secretResource(secret).key()] = secretResource(secret)
	}
}

func chartAccessLabels() map[string]string {
	return map[string]string{
		ManagedByLabel:           "Helm",
		"app.kubernetes.io/name": "octoba",
		ComponentLabel:           "common",
	}
}

func dispatcherLabels(identity repository.Identity, configName string) map[string]string {
	labels := ResourceLabels(identity, configName)
	labels[ComponentLabel] = DispatcherComponent
	return labels
}

func stateLabels(identity repository.Identity, configName string) map[string]string {
	return map[string]string{
		ManagedByLabel: managedByValue,
		InstanceLabel:  configName,
		ComponentLabel: StateComponent,
	}
}

func workLabels(labels map[string]string) map[string]string {
	work := make(map[string]string, len(labels)+1)
	for key, value := range labels {
		work[key] = value
	}
	work[ComponentLabel] = WorkComponent
	return work
}

func deletePlanCalls(plan *DeletePlan) []string {
	calls := make([]string, 0, len(plan.Operations))
	for _, operation := range plan.Operations {
		switch operation.Action {
		case ActionDeleteDispatcher:
			calls = append(calls, "dispatcher/"+operation.Resource.Name)
		case ActionDeleteState:
			calls = append(calls, "state/"+operation.Resource.Name)
		case ActionDeleteConsumer:
			calls = append(calls, "consumer/"+operation.Consumer)
		default:
			calls = append(calls, operation.Resource.Kind+"/"+operation.Resource.Name)
		}
	}
	return calls
}

type fakeConsumerClient struct {
	deleted []string
	missing bool
	err     error
}

func (f *fakeConsumerClient) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	f.deleted = append(f.deleted, stream+"/"+consumer)
	if f.err != nil {
		return f.err
	}
	if f.missing {
		return nats.ErrConsumerNotFound
	}
	return nil
}
