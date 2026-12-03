package apply

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// StateComponent marks a dispatcher state ConfigMap.
	StateComponent = "dispatcher-state"
	// ConsumerPrefix starts the name of every dispatcher consumer.
	ConsumerPrefix = "octoba-"

	stateConfigMapSuffix = "-state"
)

// ConsumerClient deletes the durable consumers Octoba created on a stream.
type ConsumerClient interface {
	DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error
}

// DeleteAction is what a delete plan does at one step.
type DeleteAction string

const (
	// ActionDeleteDispatcher removes a dispatcher ConfigMap.
	ActionDeleteDispatcher DeleteAction = "delete-dispatcher"
	// ActionDeleteState removes a dispatcher state ConfigMap.
	ActionDeleteState DeleteAction = "delete-state"
	// ActionDeleteConsumer removes a durable consumer from the stream.
	ActionDeleteConsumer DeleteAction = "delete-consumer"
	// ActionDeleteResource removes a workflow resource.
	ActionDeleteResource DeleteAction = "delete-resource"
)

// DeleteOperation is one step in a delete plan.
type DeleteOperation struct {
	Action   DeleteAction
	Resource Resource
	Consumer string
}

// DeletePlan is the ordered set of changes delete makes.
type DeletePlan struct {
	Operations []DeleteOperation
}

// DeleteInputs are the validated inputs for deleting a config set.
type DeleteInputs struct {
	Set      *config.Set
	Identity repository.Identity
	Config   string
}

// DeleteRuntime holds the clients delete uses.
type DeleteRuntime struct {
	Resources ResourceStore
	Consumers ConsumerClient
	Stream    string
}

// BuildDeletePlan returns the ordered operations that remove a repository's
// resources. Without Config it selects every config file for the repository.
// With Config it selects only that config file.
func BuildDeletePlan(inputs DeleteInputs, existing ExistingResources) (*DeletePlan, error) {
	names := deleteConfigNames(inputs, existing)
	octobaNamespace := deleteOctobaNamespace(inputs.Set)
	var dispatchers []DeleteOperation
	var states []DeleteOperation
	var consumers []DeleteOperation
	dispatcherKeys := make(map[resourceKey]struct{})
	stateKeys := make(map[resourceKey]struct{})

	for _, name := range names {
		dispatcher := namedConfigMapResource(
			octobaNamespace,
			RenderDispatcherConfigMapName(inputs.Identity.Identifier, name),
		)
		appendDeleteResource(&dispatchers, ActionDeleteDispatcher, dispatcherKeys, dispatcher)
		state := namedConfigMapResource(
			octobaNamespace,
			RenderStateConfigMapName(inputs.Identity.Identifier, name),
		)
		appendDeleteResource(&states, ActionDeleteState, stateKeys, state)
		consumers = append(consumers, DeleteOperation{
			Action:   ActionDeleteConsumer,
			Consumer: RenderConsumerName(inputs.Identity.Identifier, name),
		})
	}

	for _, configMap := range existing.ConfigMaps {
		if configMap == nil || !deleteSelected(configMap.Labels, inputs) {
			continue
		}
		resource := configMapResource(configMap)
		switch configMap.Labels[ComponentLabel] {
		case DispatcherComponent:
			appendDeleteResource(&dispatchers, ActionDeleteDispatcher, dispatcherKeys, resource)
		case StateComponent:
			if configMap.Annotations[RepositoryAnnotation] == inputs.Identity.Annotation {
				appendDeleteResource(&states, ActionDeleteState, stateKeys, resource)
			}
		}
	}

	var workflowTemplates []DeleteOperation
	var configMaps []DeleteOperation
	var roleBindings []DeleteOperation
	var secrets []DeleteOperation

	for _, template := range existing.WorkflowTemplates {
		if template == nil || !deleteSelected(template.Labels, inputs) {
			continue
		}
		resource := Resource{
			APIVersion:  WorkflowTemplateAPIVersion,
			Kind:        WorkflowTemplateKind,
			Namespace:   template.Namespace,
			Name:        template.Name,
			Labels:      template.Labels,
			Annotations: template.Annotations,
			Object:      template,
		}
		workflowTemplates = append(workflowTemplates, DeleteOperation{Action: ActionDeleteResource, Resource: resource})
	}
	for _, configMap := range existing.ConfigMaps {
		if configMap == nil || !deleteSelected(configMap.Labels, inputs) {
			continue
		}
		if configMap.Labels[ComponentLabel] == DispatcherComponent ||
			configMap.Labels[ComponentLabel] == StateComponent {
			continue
		}
		resource := configMapResource(configMap)
		if _, ok := dispatcherKeys[resource.key()]; ok {
			continue
		}
		if _, ok := stateKeys[resource.key()]; ok {
			continue
		}
		configMaps = append(configMaps, DeleteOperation{Action: ActionDeleteResource, Resource: resource})
	}
	for _, roleBinding := range existing.RoleBindings {
		if roleBinding == nil || !deleteSelected(roleBinding.Labels, inputs) {
			continue
		}
		roleBindings = append(roleBindings, DeleteOperation{
			Action:   ActionDeleteResource,
			Resource: roleBindingResource(roleBinding),
		})
	}
	for _, secret := range existing.Secrets {
		if secret == nil || !deleteSelected(secret.Labels, inputs) {
			continue
		}
		secrets = append(secrets, DeleteOperation{
			Action:   ActionDeleteResource,
			Resource: secretResource(secret),
		})
	}

	operations := make([]DeleteOperation, 0,
		len(dispatchers)+len(states)+len(consumers)+len(workflowTemplates)+len(configMaps)+len(roleBindings)+len(secrets))
	operations = append(operations, sortedDeleteOperations(dispatchers)...)
	operations = append(operations, sortedDeleteOperations(states)...)
	operations = append(operations, sortedConsumers(consumers)...)
	operations = append(operations, sortedDeleteOperations(workflowTemplates)...)
	operations = append(operations, sortedDeleteOperations(configMaps)...)
	operations = append(operations, sortedDeleteOperations(roleBindings)...)
	operations = append(operations, sortedDeleteOperations(secrets)...)

	return &DeletePlan{Operations: operations}, nil
}

// DeleteConfigSet reads the repository's existing resources and removes them in
// delete order. It leaves stream subjects, shared resources, source Secrets,
// and existing Workflows alone.
func DeleteConfigSet(ctx context.Context, inputs DeleteInputs, runtime DeleteRuntime) error {
	if runtime.Resources == nil {
		return fmt.Errorf("delete: resource store is nil")
	}

	namespaces := deleteNamespaces(inputs.Set)
	existing, err := runtime.Resources.ListExisting(ctx, namespaces)
	if err != nil {
		return err
	}

	plan, err := BuildDeletePlan(inputs, existing)
	if err != nil {
		return err
	}

	executor := &DeleteExecutor{
		Resources: runtime.Resources,
		Consumers: runtime.Consumers,
		Stream:    runtime.Stream,
	}
	return executor.Execute(ctx, plan)
}

// DeleteExecutor performs the client calls for a delete plan.
type DeleteExecutor struct {
	Resources ResourceStore
	Consumers ConsumerClient
	Stream    string
}

// Execute runs every operation in delete order.
func (e *DeleteExecutor) Execute(ctx context.Context, plan *DeletePlan) error {
	if plan == nil {
		return nil
	}
	for _, operation := range plan.Operations {
		if err := e.execute(ctx, operation); err != nil {
			return err
		}
	}
	return nil
}

func (e *DeleteExecutor) execute(ctx context.Context, operation DeleteOperation) error {
	switch operation.Action {
	case ActionDeleteConsumer:
		if e.Consumers == nil {
			return fmt.Errorf("delete consumer %q: NATS client is nil", operation.Consumer)
		}
		err := e.Consumers.DeleteConsumer(e.Stream, operation.Consumer)
		if errors.Is(err, nats.ErrConsumerNotFound) || errors.Is(err, nats.ErrStreamNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("delete consumer %q on stream %q: %w", operation.Consumer, e.Stream, err)
		}
		return nil
	default:
		if e.Resources == nil {
			return fmt.Errorf("delete %s %q: resource store is nil", operation.Resource.Kind, operation.Resource.Name)
		}
		return e.Resources.Delete(ctx, operation.Resource)
	}
}

func deleteConfigNames(inputs DeleteInputs, existing ExistingResources) []string {
	if inputs.Config != "" {
		return []string{inputs.Config}
	}

	seen := make(map[string]struct{})
	if inputs.Set != nil {
		for _, cfg := range inputs.Set.Configs {
			if cfg != nil && cfg.Name != "" {
				seen[cfg.Name] = struct{}{}
			}
		}
	}
	for _, resource := range existing.allResources() {
		if resource.Labels[ManagedByLabel] != managedByValue ||
			resource.Labels[PartOfLabel] != inputs.Identity.Identifier {
			continue
		}
		if name := resource.Labels[InstanceLabel]; name != "" {
			seen[name] = struct{}{}
		}
	}
	for _, configMap := range existing.ConfigMaps {
		if configMap == nil ||
			configMap.Labels[ManagedByLabel] != managedByValue ||
			configMap.Labels[ComponentLabel] != StateComponent ||
			configMap.Annotations[RepositoryAnnotation] != inputs.Identity.Annotation {
			continue
		}
		if name := configMap.Labels[InstanceLabel]; name != "" {
			seen[name] = struct{}{}
		}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func deleteSelected(labels map[string]string, inputs DeleteInputs) bool {
	if labels[ManagedByLabel] != managedByValue {
		return false
	}
	if labels[PartOfLabel] != inputs.Identity.Identifier {
		return false
	}
	if inputs.Config != "" {
		return labels[InstanceLabel] == inputs.Config
	}
	return true
}

func deleteNamespaces(set *config.Set) []string {
	seen := map[string]struct{}{deleteOctobaNamespace(set): {}}
	if set != nil {
		for _, cfg := range set.Configs {
			if cfg != nil && cfg.Namespace != "" {
				seen[cfg.Namespace] = struct{}{}
			}
		}
	}

	namespaces := make([]string, 0, len(seen))
	for namespace := range seen {
		namespaces = append(namespaces, namespace)
	}
	sort.Strings(namespaces)
	return namespaces
}

func deleteOctobaNamespace(set *config.Set) string {
	if set != nil && set.OctobaNamespace != "" {
		return set.OctobaNamespace
	}
	return config.DefaultOctobaNamespace
}

func namedConfigMapResource(namespace, name string) Resource {
	return configMapResource(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
	})
}

func appendDeleteResource(operations *[]DeleteOperation, action DeleteAction, seen map[resourceKey]struct{}, resource Resource) {
	key := resource.key()
	if _, ok := seen[key]; ok {
		return
	}
	seen[key] = struct{}{}
	*operations = append(*operations, DeleteOperation{Action: action, Resource: resource})
}

func sortedDeleteOperations(operations []DeleteOperation) []DeleteOperation {
	sorted := append([]DeleteOperation(nil), operations...)
	sort.Slice(sorted, func(left, right int) bool {
		leftResource := sorted[left].Resource
		rightResource := sorted[right].Resource
		if leftResource.Namespace != rightResource.Namespace {
			return leftResource.Namespace < rightResource.Namespace
		}
		return leftResource.Name < rightResource.Name
	})
	return sorted
}

func sortedConsumers(operations []DeleteOperation) []DeleteOperation {
	sorted := append([]DeleteOperation(nil), operations...)
	sort.Slice(sorted, func(left, right int) bool {
		return sorted[left].Consumer < sorted[right].Consumer
	})
	return sorted
}

func (r ExistingResources) allResources() []Resource {
	index := newResourceIndex(r)
	return index.all()
}
