package apply

import (
	"fmt"
	"sort"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
)

const (
	// StreamKind identifies the stream subject step in an apply plan.
	StreamKind = "Stream"
	// ConfigMapKind identifies a ConfigMap in an apply plan.
	ConfigMapKind = "ConfigMap"
	// RoleBindingKind identifies a RoleBinding in an apply plan.
	RoleBindingKind = "RoleBinding"
	// SecretKind identifies a Secret in an apply plan.
	SecretKind = "Secret"
)

// Action is what an apply plan does to one resource.
type Action string

const (
	// ActionAddStreamSubjects adds missing subjects to the stream.
	ActionAddStreamSubjects Action = "add-stream-subjects"
	// ActionCreate creates a missing resource.
	ActionCreate Action = "create"
	// ActionUpdate replaces a managed resource.
	ActionUpdate Action = "update"
	// ActionDelete removes a managed resource the config no longer produces.
	ActionDelete Action = "delete"
)

// ConfigResources are the rendered resources for one config file.
type ConfigResources struct {
	Config         *config.Config
	Workflows      *WorkflowResources
	Dispatcher     *corev1.ConfigMap
	OpenCodeSecret *corev1.Secret
	OpenCodeKeys   map[string][]byte
}

// ExistingResources are the cluster resources apply found for the repository.
type ExistingResources struct {
	WorkflowTemplates []*WorkflowTemplate
	CronWorkflows     []*CronWorkflow
	ConfigMaps        []*corev1.ConfigMap
	RoleBindings      []*rbacv1.RoleBinding
	Secrets           []*corev1.Secret
}

// Resource is one Kubernetes object in an apply plan.
type Resource struct {
	APIVersion  string
	Kind        string
	Namespace   string
	Name        string
	Labels      map[string]string
	Annotations map[string]string
	Object      any
}

// Operation is one step in an apply plan.
type Operation struct {
	Action   Action
	Resource Resource
	Subjects []string
}

// Plan is the ordered set of changes apply makes.
type Plan struct {
	Operations []Operation
}

type resourceKey struct {
	kind      string
	namespace string
	name      string
}

// BuildPlan returns the ordered operations that converge the cluster on the
// rendered config resources. It validates name conflicts before it returns any
// operation, so a conflict leaves every existing resource unchanged.
func BuildPlan(identity repository.Identity, rendered []*ConfigResources, existing ExistingResources) (*Plan, error) {
	if len(rendered) == 0 {
		return &Plan{}, nil
	}

	index := newResourceIndex(existing)
	generated := make(map[resourceKey]struct{})
	configNames := make(map[string]struct{}, len(rendered))
	configs := make([]*config.Config, 0, len(rendered))
	var secretOperations []Operation
	var workflowOperations []Operation
	var dispatcherOperations []Operation

	for _, item := range rendered {
		if item == nil || item.Config == nil {
			return nil, fmt.Errorf("build apply plan: config is nil")
		}
		cfg := item.Config
		configNames[cfg.Name] = struct{}{}
		configs = append(configs, cfg)

		if item.OpenCodeSecret != nil {
			operation, err := planResource(secretResource(item.OpenCodeSecret), index, identity, cfg.Name, generated)
			if err != nil {
				return nil, err
			}
			secretOperations = append(secretOperations, operation)
		}

		workflowResources, err := plannedWorkflowResources(item.Workflows)
		if err != nil {
			return nil, err
		}
		for _, resource := range workflowResources {
			operation, err := planResource(resource, index, identity, cfg.Name, generated)
			if err != nil {
				return nil, err
			}
			workflowOperations = append(workflowOperations, operation)
		}

		dispatcher, err := plannedDispatcherResource(item.Dispatcher)
		if err != nil {
			return nil, err
		}
		operation, err := planResource(dispatcher, index, identity, cfg.Name, generated)
		if err != nil {
			return nil, err
		}
		dispatcherOperations = append(dispatcherOperations, operation)
	}

	deleteOperations := planDeletions(index, identity, configNames, generated)

	operations := make([]Operation, 0, 1+len(secretOperations)+len(workflowOperations)+len(dispatcherOperations)+len(deleteOperations))
	if required := StreamSubjects(&config.Set{Configs: configs}); len(required) > 0 {
		operations = append(operations, Operation{
			Action:   ActionAddStreamSubjects,
			Resource: Resource{Kind: StreamKind},
			Subjects: required,
		})
	}
	operations = append(operations, sortedOperations(secretOperations)...)
	operations = append(operations, sortedOperations(workflowOperations)...)
	operations = append(operations, sortedOperations(dispatcherOperations)...)
	operations = append(operations, sortedOperations(deleteOperations)...)

	return &Plan{Operations: operations}, nil
}

func plannedWorkflowResources(resources *WorkflowResources) ([]Resource, error) {
	if resources == nil {
		return nil, fmt.Errorf("build apply plan: workflow resources are nil")
	}

	planned := make([]Resource, 0, len(resources.WorkflowTemplates)+len(resources.WorkConfigMaps))
	for _, template := range resources.WorkflowTemplates {
		if template == nil {
			return nil, fmt.Errorf("build apply plan: WorkflowTemplate is nil")
		}
		planned = append(planned, Resource{
			APIVersion:  WorkflowTemplateAPIVersion,
			Kind:        WorkflowTemplateKind,
			Namespace:   template.Namespace,
			Name:        template.Name,
			Labels:      template.Labels,
			Annotations: template.Annotations,
			Object:      template,
		})
	}
	for _, configMap := range resources.WorkConfigMaps {
		if configMap == nil {
			return nil, fmt.Errorf("build apply plan: work ConfigMap is nil")
		}
		planned = append(planned, configMapResource(configMap))
	}
	return planned, nil
}

func plannedDispatcherResource(configMap *corev1.ConfigMap) (Resource, error) {
	if configMap == nil {
		return Resource{}, fmt.Errorf("build apply plan: dispatcher ConfigMap is nil")
	}
	return configMapResource(configMap), nil
}

func planResource(
	resource Resource,
	existing *resourceIndex,
	identity repository.Identity,
	configName string,
	generated map[resourceKey]struct{},
) (Operation, error) {
	key := resource.key()
	if _, ok := generated[key]; ok {
		return Operation{}, fmt.Errorf(
			"%s %q in namespace %q was generated more than once",
			resource.Kind,
			resource.Name,
			resource.Namespace,
		)
	}
	generated[key] = struct{}{}

	current, ok := existing.get(key)
	if !ok {
		return Operation{Action: ActionCreate, Resource: resource}, nil
	}
	if !ownedBy(current, identity, configName) {
		return Operation{}, conflictError(resource, current, identity, configName)
	}
	return Operation{Action: ActionUpdate, Resource: resource}, nil
}

func planDeletions(
	existing *resourceIndex,
	identity repository.Identity,
	configNames map[string]struct{},
	generated map[resourceKey]struct{},
) []Operation {
	operations := make([]Operation, 0)
	for _, resource := range existing.all() {
		if resource.Kind == SecretKind && resource.Name == GitSecretName {
			continue
		}
		if !managedForConfig(resource, identity, configNames) {
			continue
		}
		if _, ok := generated[resource.key()]; ok {
			continue
		}
		operations = append(operations, Operation{Action: ActionDelete, Resource: resource})
	}
	return operations
}

func ownedBy(resource Resource, identity repository.Identity, configName string) bool {
	return resource.Labels[ManagedByLabel] == managedByValue &&
		resource.Labels[PartOfLabel] == identity.Identifier &&
		resource.Labels[InstanceLabel] == configName
}

func managedForConfig(resource Resource, identity repository.Identity, configNames map[string]struct{}) bool {
	if resource.Labels[ManagedByLabel] != managedByValue {
		return false
	}
	if resource.Labels[PartOfLabel] != identity.Identifier {
		return false
	}
	_, ok := configNames[resource.Labels[InstanceLabel]]
	return ok
}

func conflictError(resource Resource, existing Resource, identity repository.Identity, configName string) error {
	return fmt.Errorf(
		"%s %q in namespace %q already exists with labels %s=%q, %s=%q, %s=%q; want %s=%q, %s=%q, %s=%q",
		resource.Kind,
		resource.Name,
		resource.Namespace,
		ManagedByLabel,
		existing.Labels[ManagedByLabel],
		PartOfLabel,
		existing.Labels[PartOfLabel],
		InstanceLabel,
		existing.Labels[InstanceLabel],
		ManagedByLabel,
		managedByValue,
		PartOfLabel,
		identity.Identifier,
		InstanceLabel,
		configName,
	)
}

func (r Resource) key() resourceKey {
	return resourceKey{kind: r.Kind, namespace: r.Namespace, name: r.Name}
}

func configMapResource(configMap *corev1.ConfigMap) Resource {
	return Resource{
		APIVersion:  "v1",
		Kind:        ConfigMapKind,
		Namespace:   configMap.Namespace,
		Name:        configMap.Name,
		Labels:      configMap.Labels,
		Annotations: configMap.Annotations,
		Object:      configMap,
	}
}

func roleBindingResource(roleBinding *rbacv1.RoleBinding) Resource {
	return Resource{
		APIVersion:  rbacv1.SchemeGroupVersion.String(),
		Kind:        RoleBindingKind,
		Namespace:   roleBinding.Namespace,
		Name:        roleBinding.Name,
		Labels:      roleBinding.Labels,
		Annotations: roleBinding.Annotations,
		Object:      roleBinding,
	}
}

func secretResource(secret *corev1.Secret) Resource {
	return Resource{
		APIVersion:  "v1",
		Kind:        SecretKind,
		Namespace:   secret.Namespace,
		Name:        secret.Name,
		Labels:      secret.Labels,
		Annotations: secret.Annotations,
		Object:      secret,
	}
}

type resourceIndex struct {
	resources map[resourceKey]Resource
}

func newResourceIndex(existing ExistingResources) *resourceIndex {
	index := &resourceIndex{resources: make(map[resourceKey]Resource)}
	for _, template := range existing.WorkflowTemplates {
		if template == nil {
			continue
		}
		index.add(Resource{
			APIVersion:  WorkflowTemplateAPIVersion,
			Kind:        WorkflowTemplateKind,
			Namespace:   template.Namespace,
			Name:        template.Name,
			Labels:      template.Labels,
			Annotations: template.Annotations,
			Object:      template,
		})
	}
	for _, configMap := range existing.ConfigMaps {
		if configMap == nil {
			continue
		}
		index.add(configMapResource(configMap))
	}
	for _, roleBinding := range existing.RoleBindings {
		if roleBinding == nil {
			continue
		}
		index.add(roleBindingResource(roleBinding))
	}
	for _, secret := range existing.Secrets {
		if secret == nil {
			continue
		}
		index.add(secretResource(secret))
	}
	return index
}

func (i *resourceIndex) add(resource Resource) {
	i.resources[resource.key()] = resource
}

func (i *resourceIndex) get(key resourceKey) (Resource, bool) {
	resource, ok := i.resources[key]
	return resource, ok
}

func (i *resourceIndex) all() []Resource {
	resources := make([]Resource, 0, len(i.resources))
	for _, resource := range i.resources {
		resources = append(resources, resource)
	}
	return resources
}

func sortedOperations(operations []Operation) []Operation {
	sorted := append([]Operation(nil), operations...)
	sort.Slice(sorted, func(left, right int) bool {
		leftResource := sorted[left].Resource
		rightResource := sorted[right].Resource

		leftPriority := resourceKindPriority(leftResource.Kind)
		rightPriority := resourceKindPriority(rightResource.Kind)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		if leftResource.Namespace != rightResource.Namespace {
			return leftResource.Namespace < rightResource.Namespace
		}
		return leftResource.Name < rightResource.Name
	})
	return sorted
}

func resourceKindPriority(kind string) int {
	switch kind {
	case WorkflowTemplateKind:
		return 0
	case ConfigMapKind:
		return 1
	case RoleBindingKind:
		return 2
	case SecretKind:
		return 3
	default:
		return 4
	}
}
