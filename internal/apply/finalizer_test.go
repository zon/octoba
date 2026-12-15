package apply

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestOctobaConfigStoreAddsAndRemovesFinalizer(t *testing.T) {
	object := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": OctobaConfigAPIVersion,
		"kind":       OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":      "zon-orders-1a2b3c4d",
			"namespace": "orders",
		},
	}}
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), object)
	store := NewOctobaConfigStore(dynamicClient)
	cfg := &OctobaConfig{ObjectMeta: metav1.ObjectMeta{
		Name:      "zon-orders-1a2b3c4d",
		Namespace: "orders",
	}}

	if err := store.AddFinalizer(context.Background(), cfg, OctobaConfigFinalizer); err != nil {
		t.Fatalf("AddFinalizer() error = %v", err)
	}
	stored, err := dynamicClient.Resource(octobaConfigResource).Namespace("orders").Get(
		context.Background(),
		cfg.Name,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get stored OctobaConfig: %v", err)
	}
	if !containsFinalizer(stored.GetFinalizers(), OctobaConfigFinalizer) {
		t.Errorf("finalizers = %v, want %q", stored.GetFinalizers(), OctobaConfigFinalizer)
	}
	if !HasFinalizer(cfg, OctobaConfigFinalizer) {
		t.Errorf("in-memory finalizers = %v, want %q", cfg.Finalizers, OctobaConfigFinalizer)
	}

	if err := store.RemoveFinalizer(context.Background(), cfg, OctobaConfigFinalizer); err != nil {
		t.Fatalf("RemoveFinalizer() error = %v", err)
	}
	stored, err = dynamicClient.Resource(octobaConfigResource).Namespace("orders").Get(
		context.Background(),
		cfg.Name,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get stored OctobaConfig: %v", err)
	}
	if containsFinalizer(stored.GetFinalizers(), OctobaConfigFinalizer) {
		t.Errorf("finalizers = %v, want %q removed", stored.GetFinalizers(), OctobaConfigFinalizer)
	}
	if HasFinalizer(cfg, OctobaConfigFinalizer) {
		t.Errorf("in-memory finalizers = %v, want %q removed", cfg.Finalizers, OctobaConfigFinalizer)
	}
}

func TestOctobaConfigStoreRemoveFinalizerMissingConfigIsNoop(t *testing.T) {
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	store := NewOctobaConfigStore(dynamicClient)
	cfg := &OctobaConfig{ObjectMeta: metav1.ObjectMeta{
		Name:      "zon-orders-1a2b3c4d",
		Namespace: "orders",
	}}

	if err := store.AddFinalizer(context.Background(), cfg, OctobaConfigFinalizer); err == nil {
		t.Fatal("AddFinalizer() error = nil, want not found")
	}
	if err := store.RemoveFinalizer(context.Background(), cfg, OctobaConfigFinalizer); err != nil {
		t.Fatalf("RemoveFinalizer() error = %v, want nil", err)
	}
}
