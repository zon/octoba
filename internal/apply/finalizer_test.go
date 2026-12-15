package apply

import (
	"context"
	"fmt"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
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

func TestOctobaConfigStoreRetriesFinalizerUpdateConflict(t *testing.T) {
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

	updates := 0
	dynamicClient.PrependReactor("update", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
		updates++
		if updates == 1 {
			return true, nil, apierrors.NewConflict(
				schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
				cfg.Name,
				fmt.Errorf("modified"),
			)
		}
		return false, nil, nil
	})

	if err := store.AddFinalizer(context.Background(), cfg, OctobaConfigFinalizer); err != nil {
		t.Fatalf("AddFinalizer() error = %v", err)
	}
	if updates != 2 {
		t.Errorf("updates = %d, want 2", updates)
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
}
