package controller

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestKubernetesStatusStoreSkipsUnchangedStatus(t *testing.T) {
	cfg := testConfig()
	cfg.Status = apply.OctobaConfigStatus{
		ObservedGeneration: 7,
		Conditions: []apply.OctobaCondition{{
			Type:               "Ready",
			Status:             "True",
			Reason:             ReasonReconciled,
			Message:            "Applied 2 workflows",
			LastTransitionTime: metav1.NewTime(time.Date(2026, 12, 15, 10, 30, 0, 0, time.Local)),
			ObservedGeneration: 7,
		}},
		Epoch:              "2026-12-15T10:30:00Z",
		Consumer:           "octoba-orders",
		Resume:             4000000000,
		RegisteredSubjects: []string{"orders.created", "orders.done"},
		Patterns: subjects.Sequences{
			"orders-created": {"orders.created": 4000000000},
		},
	}
	client := statusTestClient(t, cfg, statusJSONMap(t, cfg.Status))

	store := &KubernetesStatusStore{Dynamic: client}
	if err := store.UpdateStatus(context.Background(), cfg); err != nil {
		t.Fatalf("UpdateStatus() error = %v", err)
	}
	if updates := statusUpdateActions(client); updates != 0 {
		t.Errorf("status updates = %d, want 0", updates)
	}
}

func TestKubernetesStatusStoreWritesJSONStatus(t *testing.T) {
	cfg := testConfig()
	cfg.Status = apply.OctobaConfigStatus{
		ObservedGeneration: 7,
		Conditions: []apply.OctobaCondition{{
			Type:               "Ready",
			Status:             "True",
			Reason:             ReasonReconciled,
			Message:            "Applied 2 workflows",
			LastTransitionTime: metav1.NewTime(time.Date(2026, 12, 15, 10, 30, 0, 0, time.Local)),
			ObservedGeneration: 7,
		}},
		Resume: 4000000000,
		Patterns: subjects.Sequences{
			"orders-created": {"orders.created": 4000000000},
		},
	}
	client := statusTestClient(t, cfg, nil)

	store := &KubernetesStatusStore{Dynamic: client}
	if err := store.UpdateStatus(context.Background(), cfg); err != nil {
		t.Fatalf("UpdateStatus() error = %v", err)
	}
	if updates := statusUpdateActions(client); updates != 1 {
		t.Fatalf("status updates = %d, want 1", updates)
	}

	resource := client.Resource(octobaConfigResource).Namespace(cfg.Namespace)
	stored, err := resource.Get(context.Background(), cfg.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OctobaConfig: %v", err)
	}
	status, ok := stored.Object["status"].(map[string]interface{})
	if !ok {
		t.Fatalf("stored status = %T, want map", stored.Object["status"])
	}
	for _, key := range []string{"kind", "apiVersion"} {
		if _, ok := status[key]; ok {
			t.Errorf("stored status has %q", key)
		}
	}

	if err := store.UpdateStatus(context.Background(), cfg); err != nil {
		t.Fatalf("second UpdateStatus() error = %v", err)
	}
	if updates := statusUpdateActions(client); updates != 1 {
		t.Errorf("status updates after second call = %d, want 1", updates)
	}
}

func statusJSONMap(t *testing.T, status apply.OctobaConfigStatus) map[string]interface{} {
	t.Helper()
	data, err := json.Marshal(&status)
	if err != nil {
		t.Fatalf("encode status: %v", err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	return decoded
}

func statusTestClient(
	t *testing.T,
	cfg *apply.OctobaConfig,
	status map[string]interface{},
) *dynamicfake.FakeDynamicClient {
	t.Helper()
	object := map[string]interface{}{
		"apiVersion": apply.OctobaConfigAPIVersion,
		"kind":       apply.OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":      cfg.Name,
			"namespace": cfg.Namespace,
		},
	}
	if status != nil {
		object["status"] = status
	}
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
		},
		&unstructured.Unstructured{Object: object},
	)
}

func statusUpdateActions(client *dynamicfake.FakeDynamicClient) int {
	updates := 0
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" && action.GetSubresource() == "status" {
			updates++
		}
	}
	return updates
}
