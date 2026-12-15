package apply

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

var (
	workflowTemplateResource = schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "workflowtemplates",
	}
	cronWorkflowResource = schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "cronworkflows",
	}
)

// ResourceStore reads the cluster resources apply plans against and writes
// the resources in an apply plan.
type ResourceStore interface {
	ListExisting(ctx context.Context, namespaces []string) (ExistingResources, error)
	ListCronWorkflows(ctx context.Context, namespaces []string) ([]*CronWorkflow, error)
	Create(ctx context.Context, resource Resource) error
	Update(ctx context.Context, resource Resource) error
	Delete(ctx context.Context, resource Resource) error
}

// KubernetesResourceStore reads and writes apply resources through the
// Kubernetes and dynamic clients.
type KubernetesResourceStore struct {
	Client  kubernetes.Interface
	Dynamic dynamic.Interface
}

// NewKubernetesResourceStore returns a store backed by the given clients.
func NewKubernetesResourceStore(client kubernetes.Interface, dynamicClient dynamic.Interface) *KubernetesResourceStore {
	return &KubernetesResourceStore{Client: client, Dynamic: dynamicClient}
}

// ListExisting returns the WorkflowTemplates, ConfigMaps, RoleBindings, and
// Secrets in the namespaces. It reads unmanaged resources too so BuildPlan can
// reject name conflicts. It does not list CronWorkflows because that CRD is
// optional. Call ListCronWorkflows for them.
func (s *KubernetesResourceStore) ListExisting(ctx context.Context, namespaces []string) (ExistingResources, error) {
	var existing ExistingResources
	for _, namespace := range namespaces {
		configMaps, err := s.Client.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return ExistingResources{}, fmt.Errorf("list ConfigMaps in namespace %q: %w", namespace, err)
		}
		for index := range configMaps.Items {
			existing.ConfigMaps = append(existing.ConfigMaps, configMaps.Items[index].DeepCopy())
		}

		roleBindings, err := s.Client.RbacV1().RoleBindings(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return ExistingResources{}, fmt.Errorf("list RoleBindings in namespace %q: %w", namespace, err)
		}
		for index := range roleBindings.Items {
			existing.RoleBindings = append(existing.RoleBindings, roleBindings.Items[index].DeepCopy())
		}

		secrets, err := s.Client.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return ExistingResources{}, fmt.Errorf("list Secrets in namespace %q: %w", namespace, err)
		}
		for index := range secrets.Items {
			existing.Secrets = append(existing.Secrets, secrets.Items[index].DeepCopy())
		}

		templates, err := s.listWorkflowTemplates(ctx, namespace)
		if err != nil {
			return ExistingResources{}, err
		}
		existing.WorkflowTemplates = append(existing.WorkflowTemplates, templates...)
	}
	return existing, nil
}

// ListCronWorkflows returns the CronWorkflows in the namespaces. A cluster
// without the CronWorkflow CRD returns none, so trigger-only configs need no
// CronWorkflow CRD.
func (s *KubernetesResourceStore) ListCronWorkflows(ctx context.Context, namespaces []string) ([]*CronWorkflow, error) {
	var cronWorkflows []*CronWorkflow
	for _, namespace := range namespaces {
		found, err := s.listCronWorkflows(ctx, namespace)
		if err != nil {
			return nil, err
		}
		cronWorkflows = append(cronWorkflows, found...)
	}
	return cronWorkflows, nil
}

// Create creates one resource in the cluster.
func (s *KubernetesResourceStore) Create(ctx context.Context, resource Resource) error {
	switch object := resource.Object.(type) {
	case *WorkflowTemplate:
		return s.createWorkflowTemplate(ctx, object)
	case *CronWorkflow:
		return s.createCronWorkflow(ctx, object)
	case *corev1.ConfigMap:
		_, err := s.Client.CoreV1().ConfigMaps(resource.Namespace).Create(ctx, object, metav1.CreateOptions{})
		return wrapResourceError("create", resource, err)
	case *rbacv1.RoleBinding:
		_, err := s.Client.RbacV1().RoleBindings(resource.Namespace).Create(ctx, object, metav1.CreateOptions{})
		return wrapResourceError("create", resource, err)
	case *corev1.Secret:
		_, err := s.Client.CoreV1().Secrets(resource.Namespace).Create(ctx, object, metav1.CreateOptions{})
		return wrapResourceError("create", resource, err)
	default:
		return fmt.Errorf("create %s %q: unsupported object %T", resource.Kind, resource.Name, resource.Object)
	}
}

// Update updates one resource in the cluster.
func (s *KubernetesResourceStore) Update(ctx context.Context, resource Resource) error {
	switch object := resource.Object.(type) {
	case *WorkflowTemplate:
		return s.updateWorkflowTemplate(ctx, object)
	case *CronWorkflow:
		return s.updateCronWorkflow(ctx, object)
	case *corev1.ConfigMap:
		current, err := s.Client.CoreV1().ConfigMaps(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil {
			return wrapResourceError("get", resource, err)
		}
		desired := object.DeepCopy()
		preserveUnmanagedMetadata(&current.ObjectMeta, &desired.ObjectMeta)
		desired.ResourceVersion = current.ResourceVersion
		_, err = s.Client.CoreV1().ConfigMaps(resource.Namespace).Update(ctx, desired, metav1.UpdateOptions{})
		return wrapResourceError("update", resource, err)
	case *rbacv1.RoleBinding:
		current, err := s.Client.RbacV1().RoleBindings(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil {
			return wrapResourceError("get", resource, err)
		}
		desired := object.DeepCopy()
		preserveUnmanagedMetadata(&current.ObjectMeta, &desired.ObjectMeta)
		desired.ResourceVersion = current.ResourceVersion
		_, err = s.Client.RbacV1().RoleBindings(resource.Namespace).Update(ctx, desired, metav1.UpdateOptions{})
		return wrapResourceError("update", resource, err)
	case *corev1.Secret:
		current, err := s.Client.CoreV1().Secrets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil {
			return wrapResourceError("get", resource, err)
		}
		desired := object.DeepCopy()
		preserveUnmanagedMetadata(&current.ObjectMeta, &desired.ObjectMeta)
		desired.ResourceVersion = current.ResourceVersion
		_, err = s.Client.CoreV1().Secrets(resource.Namespace).Update(ctx, desired, metav1.UpdateOptions{})
		return wrapResourceError("update", resource, err)
	default:
		return fmt.Errorf("update %s %q: unsupported object %T", resource.Kind, resource.Name, resource.Object)
	}
}

func preserveUnmanagedMetadata(current, desired *metav1.ObjectMeta) {
	desired.Annotations = mergeStringMaps(current.Annotations, desired.Annotations)
	desired.Finalizers = mergeFinalizers(desired.Finalizers, current.Finalizers)
	desired.OwnerReferences = mergeOwnerReferences(desired.OwnerReferences, current.OwnerReferences)
}

func mergeStringMaps(existing, desired map[string]string) map[string]string {
	if len(existing) == 0 {
		return desired
	}
	merged := make(map[string]string, len(existing)+len(desired))
	for key, value := range existing {
		merged[key] = value
	}
	for key, value := range desired {
		merged[key] = value
	}
	return merged
}

func mergeFinalizers(desired, existing []string) []string {
	if len(existing) == 0 {
		return desired
	}
	merged := append([]string(nil), desired...)
	present := make(map[string]struct{}, len(merged))
	for _, finalizer := range merged {
		present[finalizer] = struct{}{}
	}
	for _, finalizer := range existing {
		if _, ok := present[finalizer]; ok {
			continue
		}
		present[finalizer] = struct{}{}
		merged = append(merged, finalizer)
	}
	return merged
}

func mergeOwnerReferences(desired, existing []metav1.OwnerReference) []metav1.OwnerReference {
	if len(existing) == 0 {
		return desired
	}
	merged := append([]metav1.OwnerReference(nil), desired...)
	for _, reference := range existing {
		if containsOwnerReference(merged, reference) {
			continue
		}
		merged = append(merged, reference)
	}
	return merged
}

func containsOwnerReference(references []metav1.OwnerReference, candidate metav1.OwnerReference) bool {
	for _, reference := range references {
		if sameOwnerReference(reference, candidate) {
			return true
		}
	}
	return false
}

func sameOwnerReference(left, right metav1.OwnerReference) bool {
	if left.UID != "" || right.UID != "" {
		return left.UID == right.UID
	}
	return left.APIVersion == right.APIVersion && left.Kind == right.Kind && left.Name == right.Name
}

// Delete removes one resource from the cluster.
func (s *KubernetesResourceStore) Delete(ctx context.Context, resource Resource) error {
	switch resource.Object.(type) {
	case *WorkflowTemplate:
		return s.deleteWorkflowTemplate(ctx, resource)
	case *CronWorkflow:
		return s.deleteCronWorkflow(ctx, resource)
	case *corev1.ConfigMap:
		err := s.Client.CoreV1().ConfigMaps(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return wrapResourceError("delete", resource, err)
	case *rbacv1.RoleBinding:
		err := s.Client.RbacV1().RoleBindings(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return wrapResourceError("delete", resource, err)
	case *corev1.Secret:
		err := s.Client.CoreV1().Secrets(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return wrapResourceError("delete", resource, err)
	default:
		return fmt.Errorf("delete %s %q: unsupported object %T", resource.Kind, resource.Name, resource.Object)
	}
}

func (s *KubernetesResourceStore) listWorkflowTemplates(ctx context.Context, namespace string) ([]*WorkflowTemplate, error) {
	if s.Dynamic == nil {
		return nil, fmt.Errorf("list WorkflowTemplates in namespace %q: dynamic client is nil", namespace)
	}

	list, err := s.Dynamic.Resource(workflowTemplateResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list WorkflowTemplates in namespace %q: %w", namespace, err)
	}

	templates := make([]*WorkflowTemplate, 0, len(list.Items))
	for index := range list.Items {
		template := &WorkflowTemplate{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(list.Items[index].Object, template); err != nil {
			return nil, fmt.Errorf("decode WorkflowTemplate %q in namespace %q: %w", list.Items[index].GetName(), namespace, err)
		}
		templates = append(templates, template)
	}
	return templates, nil
}

func (s *KubernetesResourceStore) listCronWorkflows(ctx context.Context, namespace string) ([]*CronWorkflow, error) {
	if s.Dynamic == nil {
		return nil, fmt.Errorf("list CronWorkflows in namespace %q: dynamic client is nil", namespace)
	}

	list, err := s.Dynamic.Resource(cronWorkflowResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list CronWorkflows in namespace %q: %w", namespace, err)
	}

	cronWorkflows := make([]*CronWorkflow, 0, len(list.Items))
	for index := range list.Items {
		cronWorkflow := &CronWorkflow{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(list.Items[index].Object, cronWorkflow); err != nil {
			return nil, fmt.Errorf("decode CronWorkflow %q in namespace %q: %w", list.Items[index].GetName(), namespace, err)
		}
		cronWorkflows = append(cronWorkflows, cronWorkflow)
	}
	return cronWorkflows, nil
}

func (s *KubernetesResourceStore) createWorkflowTemplate(ctx context.Context, template *WorkflowTemplate) error {
	if s.Dynamic == nil {
		return fmt.Errorf("create WorkflowTemplate %q: dynamic client is nil", template.Name)
	}

	object, err := workflowTemplateObject(template)
	if err != nil {
		return err
	}
	_, err = s.Dynamic.Resource(workflowTemplateResource).Namespace(template.Namespace).Create(ctx, object, metav1.CreateOptions{})
	return wrapResourceError("create", workflowTemplateResourceObject(template), err)
}

func (s *KubernetesResourceStore) updateWorkflowTemplate(ctx context.Context, template *WorkflowTemplate) error {
	if s.Dynamic == nil {
		return fmt.Errorf("update WorkflowTemplate %q: dynamic client is nil", template.Name)
	}

	current, err := s.Dynamic.Resource(workflowTemplateResource).Namespace(template.Namespace).Get(ctx, template.Name, metav1.GetOptions{})
	if err != nil {
		return wrapResourceError("get", workflowTemplateResourceObject(template), err)
	}

	desired, err := workflowTemplateObject(template)
	if err != nil {
		return err
	}
	object, err := mergeRenderedObject(current, desired, workflowTemplateRenderedFields)
	if err != nil {
		return fmt.Errorf("update WorkflowTemplate %q: %w", template.Name, err)
	}

	_, err = s.Dynamic.Resource(workflowTemplateResource).Namespace(template.Namespace).Update(ctx, object, metav1.UpdateOptions{})
	return wrapResourceError("update", workflowTemplateResourceObject(template), err)
}

func (s *KubernetesResourceStore) deleteWorkflowTemplate(ctx context.Context, resource Resource) error {
	if s.Dynamic == nil {
		return fmt.Errorf("delete WorkflowTemplate %q: dynamic client is nil", resource.Name)
	}

	err := s.Dynamic.Resource(workflowTemplateResource).Namespace(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return wrapResourceError("delete", resource, err)
}

func (s *KubernetesResourceStore) createCronWorkflow(ctx context.Context, cronWorkflow *CronWorkflow) error {
	if s.Dynamic == nil {
		return fmt.Errorf("create CronWorkflow %q: dynamic client is nil", cronWorkflow.Name)
	}

	object, err := cronWorkflowObject(cronWorkflow)
	if err != nil {
		return err
	}
	_, err = s.Dynamic.Resource(cronWorkflowResource).Namespace(cronWorkflow.Namespace).Create(ctx, object, metav1.CreateOptions{})
	return wrapResourceError("create", cronWorkflowResourceObject(cronWorkflow), err)
}

func (s *KubernetesResourceStore) updateCronWorkflow(ctx context.Context, cronWorkflow *CronWorkflow) error {
	if s.Dynamic == nil {
		return fmt.Errorf("update CronWorkflow %q: dynamic client is nil", cronWorkflow.Name)
	}

	current, err := s.Dynamic.Resource(cronWorkflowResource).Namespace(cronWorkflow.Namespace).Get(ctx, cronWorkflow.Name, metav1.GetOptions{})
	if err != nil {
		return wrapResourceError("get", cronWorkflowResourceObject(cronWorkflow), err)
	}

	desired, err := cronWorkflowObject(cronWorkflow)
	if err != nil {
		return err
	}
	object, err := mergeRenderedObject(current, desired, cronWorkflowRenderedFields)
	if err != nil {
		return fmt.Errorf("update CronWorkflow %q: %w", cronWorkflow.Name, err)
	}

	_, err = s.Dynamic.Resource(cronWorkflowResource).Namespace(cronWorkflow.Namespace).Update(ctx, object, metav1.UpdateOptions{})
	return wrapResourceError("update", cronWorkflowResourceObject(cronWorkflow), err)
}

func (s *KubernetesResourceStore) deleteCronWorkflow(ctx context.Context, resource Resource) error {
	if s.Dynamic == nil {
		return fmt.Errorf("delete CronWorkflow %q: dynamic client is nil", resource.Name)
	}

	err := s.Dynamic.Resource(cronWorkflowResource).Namespace(resource.Namespace).Delete(
		ctx,
		resource.Name,
		backgroundDeleteOptions(),
	)
	if apierrors.IsNotFound(err) {
		return nil
	}
	return wrapResourceError("delete", resource, err)
}

func backgroundDeleteOptions() metav1.DeleteOptions {
	policy := metav1.DeletePropagationBackground
	return metav1.DeleteOptions{PropagationPolicy: &policy}
}

var (
	workflowTemplateRenderedFields = [][]string{
		{"spec", "arguments"},
		{"spec", "entrypoint"},
		{"spec", "synchronization"},
		{"spec", "ttlStrategy"},
		{"spec", "templates"},
	}
	cronWorkflowRenderedFields = [][]string{
		{"spec", "schedules"},
		{"spec", "timezone"},
		{"spec", "concurrencyPolicy"},
		{"spec", "workflowSpec", "workflowTemplateRef"},
		{"spec", "workflowSpec", "arguments"},
	}
)

// mergeRenderedObject applies the fields Octoba renders onto the object fetched
// from the server, preserving unmodeled spec fields and metadata.
func mergeRenderedObject(current, rendered *unstructured.Unstructured, fields [][]string) (*unstructured.Unstructured, error) {
	merged := current.DeepCopy()
	for _, keys := range [][]string{{"metadata", "labels"}, {"metadata", "annotations"}} {
		if err := mergeStringMapField(merged, rendered, keys...); err != nil {
			return nil, err
		}
	}
	for _, field := range fields {
		if err := replaceField(merged, rendered, field); err != nil {
			return nil, err
		}
	}
	return merged, nil
}

func mergeStringMapField(current, rendered *unstructured.Unstructured, keys ...string) error {
	desired, found, err := unstructured.NestedStringMap(rendered.Object, keys...)
	if err != nil || !found {
		return err
	}
	existing, _, err := unstructured.NestedStringMap(current.Object, keys...)
	if err != nil {
		return err
	}
	if existing == nil {
		existing = make(map[string]string, len(desired))
	}
	for key, value := range desired {
		existing[key] = value
	}
	return unstructured.SetNestedStringMap(current.Object, existing, keys...)
}

func replaceField(current, rendered *unstructured.Unstructured, keys []string) error {
	value, found, err := unstructured.NestedFieldNoCopy(rendered.Object, keys...)
	if err != nil {
		return err
	}
	if !found {
		unstructured.RemoveNestedField(current.Object, keys...)
		return nil
	}
	return unstructured.SetNestedField(current.Object, value, keys...)
}

func cronWorkflowObject(cronWorkflow *CronWorkflow) (*unstructured.Unstructured, error) {
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cronWorkflow)
	if err != nil {
		return nil, fmt.Errorf("encode CronWorkflow %q: %w", cronWorkflow.Name, err)
	}
	unstructuredObject := &unstructured.Unstructured{Object: object}
	unstructuredObject.SetAPIVersion(CronWorkflowAPIVersion)
	unstructuredObject.SetKind(CronWorkflowKind)
	return unstructuredObject, nil
}

func cronWorkflowResourceObject(cronWorkflow *CronWorkflow) Resource {
	return Resource{
		APIVersion: CronWorkflowAPIVersion,
		Kind:       CronWorkflowKind,
		Namespace:  cronWorkflow.Namespace,
		Name:       cronWorkflow.Name,
		Labels:     cronWorkflow.Labels,
	}
}

func workflowTemplateObject(template *WorkflowTemplate) (*unstructured.Unstructured, error) {
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(template)
	if err != nil {
		return nil, fmt.Errorf("encode WorkflowTemplate %q: %w", template.Name, err)
	}
	unstructuredObject := &unstructured.Unstructured{Object: object}
	unstructuredObject.SetAPIVersion(WorkflowTemplateAPIVersion)
	unstructuredObject.SetKind(WorkflowTemplateKind)
	return unstructuredObject, nil
}

func workflowTemplateResourceObject(template *WorkflowTemplate) Resource {
	return Resource{
		APIVersion: WorkflowTemplateAPIVersion,
		Kind:       WorkflowTemplateKind,
		Namespace:  template.Namespace,
		Name:       template.Name,
		Labels:     template.Labels,
	}
}

func wrapResourceError(action string, resource Resource, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s %s %q in namespace %q: %w", action, resource.Kind, resource.Name, resource.Namespace, err)
}
