package apply

import (
	"context"
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestKubernetesResourceStoreHandlesCronWorkflows(t *testing.T) {
	client := fake.NewSimpleClientset()
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			cronWorkflowResource: "CronWorkflowList",
		},
	)
	store := NewKubernetesResourceStore(client, dynamicClient)
	ctx := context.Background()
	cronWorkflow := &CronWorkflow{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "weekday-report",
			Namespace:   "orders",
			Labels:      map[string]string{ManagedByLabel: managedByValue},
			Annotations: map[string]string{RepositoryAnnotation: "example.com/orders"},
		},
		Spec: CronWorkflowSpec{
			Schedules: []string{"0 9 * * 1-5"},
			Timezone:  CronWorkflowTimezone,
			WorkflowSpec: CronWorkflowWorkflowSpec{
				WorkflowTemplateRef: &WorkflowTemplateRef{Name: "report"},
			},
		},
	}
	resource := Resource{
		APIVersion: CronWorkflowAPIVersion,
		Kind:       CronWorkflowKind,
		Namespace:  cronWorkflow.Namespace,
		Name:       cronWorkflow.Name,
		Labels:     cronWorkflow.Labels,
		Object:     cronWorkflow,
	}

	if err := store.Create(ctx, resource); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	list, err := store.ListCronWorkflows(ctx, []string{"orders"})
	if err != nil {
		t.Fatalf("ListCronWorkflows() error = %v", err)
	}
	if len(list) != 1 || list[0].Name != "weekday-report" {
		t.Errorf("CronWorkflows = %+v, want weekday-report", list)
	}

	stored, err := dynamicClient.Resource(cronWorkflowResource).Namespace("orders").Get(ctx, "weekday-report", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get created CronWorkflow: %v", err)
	}
	if err := unstructured.SetNestedField(stored.Object, int64(600), "spec", "startingDeadlineSeconds"); err != nil {
		t.Fatalf("set startingDeadlineSeconds: %v", err)
	}
	if err := unstructured.SetNestedField(stored.Object, int64(5), "spec", "workflowSpec", "parallelism"); err != nil {
		t.Fatalf("set workflowSpec.parallelism: %v", err)
	}
	if err := unstructured.SetNestedStringSlice(stored.Object, []string{"example.com/keep"}, "metadata", "finalizers"); err != nil {
		t.Fatalf("set finalizers: %v", err)
	}
	addStringMapEntry(t, stored, "keep", "metadata", "labels", "example.com/extra")
	addStringMapEntry(t, stored, "keep", "metadata", "annotations", "example.com/extra")
	if _, err := dynamicClient.Resource(cronWorkflowResource).Namespace("orders").Update(ctx, stored, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("set stored CronWorkflow metadata: %v", err)
	}

	cronWorkflow.Labels[InstanceLabel] = "orders"
	cronWorkflow.Spec.Schedules = []string{"0 10 * * *"}
	cronWorkflow.Spec.Timezone = ""
	if err := store.Update(ctx, resource); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	updated, err := dynamicClient.Resource(cronWorkflowResource).Namespace("orders").Get(ctx, "weekday-report", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated CronWorkflow: %v", err)
	}
	labels := updated.GetLabels()
	if labels[InstanceLabel] != "orders" {
		t.Errorf("instance label = %q, want orders", labels[InstanceLabel])
	}
	if labels["example.com/extra"] != "keep" {
		t.Errorf("extra label = %q, want keep", labels["example.com/extra"])
	}
	annotations := updated.GetAnnotations()
	if annotations[RepositoryAnnotation] != "example.com/orders" || annotations["example.com/extra"] != "keep" {
		t.Errorf("annotations = %v, want rendered and extra annotations", annotations)
	}
	if got := updated.GetFinalizers(); !reflect.DeepEqual(got, []string{"example.com/keep"}) {
		t.Errorf("finalizers = %v, want example.com/keep", got)
	}
	if got, found, err := unstructured.NestedStringSlice(updated.Object, "spec", "schedules"); err != nil || !found || !reflect.DeepEqual(got, []string{"0 10 * * *"}) {
		t.Errorf("spec.schedules = %v, found = %v, err = %v, want 0 10 * * *", got, found, err)
	}
	if _, found, err := unstructured.NestedFieldNoCopy(updated.Object, "spec", "timezone"); err != nil || found {
		t.Errorf("spec.timezone found = %v, err = %v, want absent", found, err)
	}
	if got, found, err := unstructured.NestedString(updated.Object, "spec", "workflowSpec", "workflowTemplateRef", "name"); err != nil || !found || got != "report" {
		t.Errorf("spec.workflowSpec.workflowTemplateRef.name = %q, found = %v, err = %v, want report", got, found, err)
	}
	if got, found, err := unstructured.NestedFieldNoCopy(updated.Object, "spec", "startingDeadlineSeconds"); err != nil || !found || got != int64(600) {
		t.Errorf("spec.startingDeadlineSeconds = %v, found = %v, err = %v, want 600", got, found, err)
	}
	if got, found, err := unstructured.NestedFieldNoCopy(updated.Object, "spec", "workflowSpec", "parallelism"); err != nil || !found || got != int64(5) {
		t.Errorf("spec.workflowSpec.parallelism = %v, found = %v, err = %v, want 5", got, found, err)
	}

	if err := store.Delete(ctx, resource); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	list, err = store.ListCronWorkflows(ctx, []string{"orders"})
	if err != nil {
		t.Fatalf("ListCronWorkflows() after delete error = %v", err)
	}
	if len(list) != 0 {
		t.Errorf("CronWorkflows after delete = %+v, want none", list)
	}
	assertBackgroundDelete(t, dynamicClient.Actions(), cronWorkflowResource.Resource)
}

func assertBackgroundDelete(t *testing.T, actions []ktesting.Action, resource string) {
	t.Helper()
	for _, action := range actions {
		deleteAction, ok := action.(ktesting.DeleteAction)
		if !ok || deleteAction.GetResource().Resource != resource {
			continue
		}
		options := deleteAction.GetDeleteOptions()
		if options.PropagationPolicy == nil ||
			*options.PropagationPolicy != metav1.DeletePropagationBackground {
			t.Errorf("%s delete propagation = %v, want Background", resource, options.PropagationPolicy)
		}
		return
	}
	t.Errorf("no %s delete action", resource)
}
