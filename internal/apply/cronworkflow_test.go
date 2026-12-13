package apply

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	cronWorkflow := &CronWorkflow{ObjectMeta: metav1.ObjectMeta{
		Name:      "weekday-report",
		Namespace: "orders",
		Labels:    map[string]string{ManagedByLabel: managedByValue},
	}}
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

	cronWorkflow.Labels[InstanceLabel] = "orders"
	if err := store.Update(ctx, resource); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	updated, err := dynamicClient.Resource(cronWorkflowResource).Namespace("orders").Get(ctx, "weekday-report", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated CronWorkflow: %v", err)
	}
	if got := updated.GetLabels()[InstanceLabel]; got != "orders" {
		t.Errorf("instance label = %q, want orders", got)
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
