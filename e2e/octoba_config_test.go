//go:build e2e

package e2e

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestOctobaConfigStatus(t *testing.T) {
	t.Run("reads dispatch state", func(t *testing.T) {
		config := renderedOctobaConfig(map[string]interface{}{
			"consumer": "octoba-orders",
			"epoch":    "2026-12-02T12:00:00Z",
			"resume":   int64(4),
			"patterns": map[string]interface{}{
				"orders-created": map[string]interface{}{"orders.created": int64(4)},
			},
		})

		status, err := octobaConfigStatus(config)
		if err != nil {
			t.Fatalf("octobaConfigStatus() error = %v", err)
		}
		want := apply.OctobaConfigStatus{
			Consumer: "octoba-orders",
			Epoch:    "2026-12-02T12:00:00Z",
			Resume:   4,
			Patterns: subjects.Sequences{
				"orders-created": {"orders.created": 4},
			},
		}
		if !reflect.DeepEqual(status, want) {
			t.Errorf("octobaConfigStatus() = %+v, want %+v", status, want)
		}
	})

	t.Run("missing status", func(t *testing.T) {
		status, err := octobaConfigStatus(renderedOctobaConfig(nil))
		if err != nil {
			t.Fatalf("octobaConfigStatus() error = %v", err)
		}
		if !reflect.DeepEqual(status, apply.OctobaConfigStatus{}) {
			t.Errorf("octobaConfigStatus() = %+v, want empty status", status)
		}
	})

	t.Run("nil config", func(t *testing.T) {
		if _, err := octobaConfigStatus(nil); err == nil {
			t.Fatal("octobaConfigStatus() error = nil, want an error")
		}
	})
}

func TestWaitForOctobaConfigStatus(t *testing.T) {
	config := renderedOctobaConfig(map[string]interface{}{
		"consumer": "octoba-orders",
		"epoch":    "2026-12-02T12:00:00Z",
		"resume":   int64(4),
		"patterns": map[string]interface{}{
			"orders-created": map[string]interface{}{"orders.created": int64(4)},
		},
	})
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{octobaConfigResource: "OctobaConfigList"},
		config,
	)

	status, err := waitForOctobaConfigStatus(context.Background(), client, "orders", "orders", time.Second)
	if err != nil {
		t.Fatalf("waitForOctobaConfigStatus() error = %v", err)
	}
	if status.Consumer != "octoba-orders" {
		t.Errorf("waitForOctobaConfigStatus() consumer = %q, want octoba-orders", status.Consumer)
	}
	if status.Resume != 4 {
		t.Errorf("waitForOctobaConfigStatus() resume = %d, want 4", status.Resume)
	}
}

func TestWaitForOctobaConfigReady(t *testing.T) {
	config := renderedOctobaConfig(map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"type": "Ready", "status": "True", "reason": "Reconciled"},
		},
	})
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{octobaConfigResource: "OctobaConfigList"},
		config,
	)

	status, err := waitForOctobaConfigReady(context.Background(), client, "orders", "orders", time.Second)
	if err != nil {
		t.Fatalf("waitForOctobaConfigReady() error = %v", err)
	}
	if len(status.Conditions) != 1 || status.Conditions[0].Reason != "Reconciled" {
		t.Errorf("waitForOctobaConfigReady() conditions = %+v, want Ready", status.Conditions)
	}
}

func renderedOctobaConfig(status map[string]interface{}) *unstructured.Unstructured {
	object := map[string]interface{}{
		"apiVersion": apply.OctobaConfigAPIVersion,
		"kind":       apply.OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":      "orders",
			"namespace": "orders",
		},
	}
	if status != nil {
		object["status"] = status
	}
	return &unstructured.Unstructured{Object: object}
}
