package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/zon/octoba/internal/apply"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

// Action is what reconciliation does to one generated resource.
type Action string

const (
	// ActionCreate creates a missing generated resource.
	ActionCreate Action = "create"
	// ActionUpdate replaces an owned generated resource.
	ActionUpdate Action = "update"
	// ActionDelete removes a generated resource the spec no longer produces.
	ActionDelete Action = "delete"
)

// Operation is one step in a reconciliation plan.
type Operation struct {
	Action   Action
	Resource apply.Resource
}

// Plan is the ordered set of changes reconciliation makes for one config.
type Plan struct {
	Operations []Operation
}

// NameConflictError reports a generated name that belongs to another config.
type NameConflictError struct {
	Resource apply.Resource
	Existing apply.Resource
}

func (e *NameConflictError) Error() string {
	return fmt.Sprintf(
		"%s %q in namespace %q is owned by another config",
		e.Resource.Kind,
		e.Resource.Name,
		e.Resource.Namespace,
	)
}

// Reconciler renders OctobaConfig resources and converges the cluster on them.
type Reconciler struct {
	Kubernetes   kubernetes.Interface
	Namespace    string
	Resources    apply.ResourceStore
	Cluster      *apply.ClusterConfig
	Secrets      SecretReader
	CRDs         CRDChecker
	Status       StatusStore
	Stream       apply.StreamClient
	Consumers    ConsumerClient
	Leases       typedcoordv1.LeaseInterface
	LeaseOptions apply.StreamLeaseOptions
	Configs      any
	ConfigStore  any
	Finalizers   any
	Finalizer    any
	Dynamic      dynamic.Interface
	Dispatch     *DispatchService
}

// Reconcile renders one config and creates, updates, or deletes its generated
// resources. It writes a Ready condition with the reason when a check fails.
func (r *Reconciler) Reconcile(ctx context.Context, cfg *apply.OctobaConfig) (reconcileErr error) {
	if cfg == nil {
		return fmt.Errorf("reconcile OctobaConfig: config is nil")
	}
	if cfg.DeletionTimestamp != nil {
		return r.finalize(ctx, cfg)
	}
	if r.Resources == nil {
		return fmt.Errorf("reconcile OctobaConfig %q: resource store is nil", cfg.Name)
	}
	if r.Cluster == nil {
		return fmt.Errorf("reconcile OctobaConfig %q: cluster config is nil", cfg.Name)
	}

	defer func() {
		reason, message := readyError(reconcileErr)
		if reconcileErr == nil {
			message = reconciledMessage(cfg)
		}
		cfg.Status.ObservedGeneration = cfg.Generation
		cfg.Status.Conditions = []apply.OctobaCondition{
			newReadyCondition(cfg, reason, message),
		}
		if err := r.updateStatus(ctx, cfg); err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
		}
	}()

	if err := r.ensureFinalizer(ctx, cfg); err != nil {
		return err
	}

	previous := consumerStatusOf(cfg)
	if err := validateNamespace(cfg, r.Cluster); err != nil {
		return err
	}
	if err := validateSpec(cfg); err != nil {
		return err
	}
	if err := validateCronWorkflowCRD(ctx, cfg, r.CRDs); err != nil {
		return err
	}
	if err := validateSecrets(ctx, cfg, r.Secrets); err != nil {
		return err
	}
	rendered, err := RenderResources(cfg, r.Cluster)
	if err != nil {
		return conditionError(ReasonInvalid, "render OctobaConfig %q: %v", cfg.Name, err)
	}
	if err := validateResourceSizes(cfg, rendered); err != nil {
		return err
	}
	stream, err := r.reconcileStream(ctx, cfg)
	if err != nil {
		return err
	}
	if err := r.reconcileRoutes(ctx, cfg); err != nil {
		return err
	}
	existing, err := r.Resources.ListExisting(ctx, []string{cfg.Namespace})
	if err != nil {
		return err
	}
	cronWorkflows, err := r.listCronWorkflowsForReconcile(ctx, cfg.Namespace, rendered)
	if err != nil {
		return err
	}
	plan, err := BuildPlan(cfg, rendered, existing, cronWorkflows)
	if err != nil {
		return err
	}
	if err := r.execute(ctx, plan); err != nil {
		return err
	}
	return r.reconcileConsumer(ctx, cfg, previous, stream)
}

// listCronWorkflowsForReconcile lists CronWorkflows so a deleted or removed
// schedule is noticed on the next event or resync. Without a schedule it can
// only find stale CronWorkflows when the CRD is installed.
func (r *Reconciler) listCronWorkflowsForReconcile(
	ctx context.Context,
	namespace string,
	rendered *Resources,
) ([]*apply.CronWorkflow, error) {
	if len(rendered.CronWorkflows) == 0 && r.CRDs != nil {
		if err := r.CRDs.CheckCRD(ctx, cronWorkflowCRDName); err != nil {
			if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
				return nil, nil
			}
			return nil, conditionError(
				ReasonInvalid,
				"check CronWorkflow CRD %q: %w",
				cronWorkflowCRDName,
				err,
			)
		}
	}
	return r.Resources.ListCronWorkflows(ctx, []string{namespace})
}

func (r *Reconciler) updateStatus(ctx context.Context, cfg *apply.OctobaConfig) error {
	if cfg.Namespace == "" || r.Status == nil {
		return nil
	}
	return r.Status.UpdateStatus(ctx, cfg)
}

func reconciledMessage(cfg *apply.OctobaConfig) string {
	count := len(cfg.Spec.Triggers) + len(cfg.Spec.Schedule)
	if count == 1 {
		return "Applied 1 workflow"
	}
	return fmt.Sprintf("Applied %d workflows", count)
}

// ReconcileAll reconciles every config and keeps going after one fails.
func (r *Reconciler) ReconcileAll(ctx context.Context, configs []*apply.OctobaConfig) error {
	var failures []error
	for _, cfg := range configs {
		if err := r.Reconcile(ctx, cfg); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// ReconcileConfig renders one config and converges the cluster on its
// generated resources.
func ReconcileConfig(
	ctx context.Context,
	cfg *apply.OctobaConfig,
	cluster *apply.ClusterConfig,
	store apply.ResourceStore,
) error {
	return (&Reconciler{Resources: store, Cluster: cluster}).Reconcile(ctx, cfg)
}

func (r *Reconciler) execute(ctx context.Context, plan *Plan) error {
	if plan == nil {
		return nil
	}
	for _, operation := range plan.Operations {
		if err := r.executeOperation(ctx, operation); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) executeOperation(ctx context.Context, operation Operation) error {
	switch operation.Action {
	case ActionCreate:
		return r.Resources.Create(ctx, operation.Resource)
	case ActionUpdate:
		return r.Resources.Update(ctx, operation.Resource)
	case ActionDelete:
		return r.Resources.Delete(ctx, operation.Resource)
	default:
		return fmt.Errorf("reconcile: unknown action %q", operation.Action)
	}
}

// BuildPlan returns the operations that converge a config's generated
// resources. It rejects a name owned by another config before returning any
// operation, so a conflict leaves every existing resource unchanged.
func BuildPlan(
	cfg *apply.OctobaConfig,
	rendered *Resources,
	existing apply.ExistingResources,
	cronWorkflows []*apply.CronWorkflow,
) (*Plan, error) {
	if cfg == nil {
		return nil, fmt.Errorf("build controller plan: config is nil")
	}
	desired, err := desiredResources(rendered)
	if err != nil {
		return nil, err
	}

	current := existingIndex(existing, cronWorkflows)
	desiredKeys := make(map[resourceKey]struct{}, len(desired))
	var upserts []Operation

	for _, resource := range desired {
		key := keyFor(resource)
		if _, ok := desiredKeys[key]; ok {
			return nil, fmt.Errorf(
				"%s %q in namespace %q was generated more than once",
				resource.Kind,
				resource.Name,
				resource.Namespace,
			)
		}
		desiredKeys[key] = struct{}{}

		found, ok := current[key]
		if !ok {
			upserts = append(upserts, Operation{Action: ActionCreate, Resource: resource})
			continue
		}
		if !ownedBy(cfg, found) {
			return nil, &NameConflictError{Resource: resource, Existing: found}
		}
		upserts = append(upserts, Operation{Action: ActionUpdate, Resource: resource})
	}

	deletes := pruneOperations(cfg, current, desiredKeys)

	sortOperations(upserts, false)
	sortOperations(deletes, true)
	operations := make([]Operation, 0, len(upserts)+len(deletes))
	operations = append(operations, upserts...)
	operations = append(operations, deletes...)
	return &Plan{Operations: operations}, nil
}

func desiredResources(rendered *Resources) ([]apply.Resource, error) {
	if rendered == nil {
		return nil, fmt.Errorf("build controller plan: rendered resources are nil")
	}

	resources := make([]apply.Resource, 0, len(rendered.WorkflowTemplates)+len(rendered.WorkConfigMaps)+len(rendered.CronWorkflows))
	for _, template := range rendered.WorkflowTemplates {
		if template == nil {
			return nil, fmt.Errorf("build controller plan: WorkflowTemplate is nil")
		}
		resources = append(resources, apply.Resource{
			APIVersion:  apply.WorkflowTemplateAPIVersion,
			Kind:        apply.WorkflowTemplateKind,
			Namespace:   template.Namespace,
			Name:        template.Name,
			Labels:      template.Labels,
			Annotations: template.Annotations,
			Object:      template,
		})
	}
	for _, cronWorkflow := range rendered.CronWorkflows {
		if cronWorkflow == nil {
			return nil, fmt.Errorf("build controller plan: CronWorkflow is nil")
		}
		resources = append(resources, apply.Resource{
			APIVersion:  apply.CronWorkflowAPIVersion,
			Kind:        apply.CronWorkflowKind,
			Namespace:   cronWorkflow.Namespace,
			Name:        cronWorkflow.Name,
			Labels:      cronWorkflow.Labels,
			Annotations: cronWorkflow.Annotations,
			Object:      cronWorkflow,
		})
	}
	for _, configMap := range rendered.WorkConfigMaps {
		if configMap == nil {
			return nil, fmt.Errorf("build controller plan: work ConfigMap is nil")
		}
		resources = append(resources, apply.Resource{
			APIVersion:  "v1",
			Kind:        apply.ConfigMapKind,
			Namespace:   configMap.Namespace,
			Name:        configMap.Name,
			Labels:      configMap.Labels,
			Annotations: configMap.Annotations,
			Object:      configMap,
		})
	}
	return resources, nil
}

func existingIndex(existing apply.ExistingResources, cronWorkflows []*apply.CronWorkflow) map[resourceKey]apply.Resource {
	index := make(map[resourceKey]apply.Resource, len(existing.WorkflowTemplates)+len(cronWorkflows)+len(existing.ConfigMaps))
	for _, template := range existing.WorkflowTemplates {
		if template == nil {
			continue
		}
		resource := apply.Resource{
			APIVersion:  apply.WorkflowTemplateAPIVersion,
			Kind:        apply.WorkflowTemplateKind,
			Namespace:   template.Namespace,
			Name:        template.Name,
			Labels:      template.Labels,
			Annotations: template.Annotations,
			Object:      template,
		}
		index[keyFor(resource)] = resource
	}
	for _, cronWorkflow := range cronWorkflows {
		if cronWorkflow == nil {
			continue
		}
		resource := apply.Resource{
			APIVersion:  apply.CronWorkflowAPIVersion,
			Kind:        apply.CronWorkflowKind,
			Namespace:   cronWorkflow.Namespace,
			Name:        cronWorkflow.Name,
			Labels:      cronWorkflow.Labels,
			Annotations: cronWorkflow.Annotations,
			Object:      cronWorkflow,
		}
		index[keyFor(resource)] = resource
	}
	for _, configMap := range existing.ConfigMaps {
		if configMap == nil {
			continue
		}
		resource := apply.Resource{
			APIVersion:  "v1",
			Kind:        apply.ConfigMapKind,
			Namespace:   configMap.Namespace,
			Name:        configMap.Name,
			Labels:      configMap.Labels,
			Annotations: configMap.Annotations,
			Object:      configMap,
		}
		index[keyFor(resource)] = resource
	}
	return index
}

func pruneOperations(
	cfg *apply.OctobaConfig,
	current map[resourceKey]apply.Resource,
	desired map[resourceKey]struct{},
) []Operation {
	var operations []Operation
	for key, resource := range current {
		if _, ok := desired[key]; ok {
			continue
		}
		if !prunable(cfg, resource) {
			continue
		}
		operations = append(operations, Operation{Action: ActionDelete, Resource: resource})
	}
	return operations
}

func prunable(cfg *apply.OctobaConfig, resource apply.Resource) bool {
	if !ownedBy(cfg, resource) {
		return false
	}
	switch resource.Kind {
	case apply.WorkflowTemplateKind, apply.CronWorkflowKind:
		return true
	case apply.ConfigMapKind:
		return resource.Labels[apply.ComponentLabel] == apply.WorkComponent
	default:
		return false
	}
}

func ownedBy(cfg *apply.OctobaConfig, resource apply.Resource) bool {
	if resource.Labels[apply.ManagedByLabel] != ManagedByValue {
		return false
	}
	if resource.Labels[apply.PartOfLabel] != identifier(cfg) {
		return false
	}
	if resource.Labels[apply.InstanceLabel] != instance(cfg) {
		return false
	}
	return resource.Annotations[apply.RepositoryAnnotation] == repositoryAnnotation(cfg)
}

type resourceKey struct {
	kind      string
	namespace string
	name      string
}

func keyFor(resource apply.Resource) resourceKey {
	return resourceKey{
		kind:      resource.Kind,
		namespace: resource.Namespace,
		name:      resource.Name,
	}
}

// sortOperations orders resources by dependency. CronWorkflows come after the
// WorkflowTemplates they reference so Argo can validate them when they appear.
// Deletes use the reverse order to remove CronWorkflows before their templates.
func sortOperations(operations []Operation, reverse bool) {
	sort.SliceStable(operations, func(left, right int) bool {
		leftResource := operations[left].Resource
		rightResource := operations[right].Resource
		leftPriority := resourcePriority(leftResource.Kind)
		rightPriority := resourcePriority(rightResource.Kind)
		if leftPriority != rightPriority {
			if reverse {
				return leftPriority > rightPriority
			}
			return leftPriority < rightPriority
		}
		if leftResource.Namespace != rightResource.Namespace {
			return leftResource.Namespace < rightResource.Namespace
		}
		return leftResource.Name < rightResource.Name
	})
}

func resourcePriority(kind string) int {
	switch kind {
	case apply.WorkflowTemplateKind:
		return 0
	case apply.ConfigMapKind:
		return 1
	case apply.CronWorkflowKind:
		return 2
	default:
		return 3
	}
}
