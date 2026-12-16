//go:build e2e

package e2e

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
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
		"observedGeneration": int64(1),
		"consumer":           "octoba-orders",
		"epoch":              "2026-12-02T12:00:00Z",
		"resume":             int64(4),
		"patterns": map[string]interface{}{
			"orders-created": map[string]interface{}{"orders.created": int64(4)},
		},
		"conditions": []interface{}{
			map[string]interface{}{
				"type":               "Ready",
				"status":             "True",
				"reason":             "Reconciled",
				"observedGeneration": int64(1),
			},
		},
	})
	config.SetGeneration(1)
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
		"observedGeneration": int64(1),
		"conditions": []interface{}{
			map[string]interface{}{
				"type":               "Ready",
				"status":             "True",
				"reason":             "Reconciled",
				"observedGeneration": int64(1),
			},
		},
	})
	config.SetGeneration(1)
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

func TestOctobaConfigReady(t *testing.T) {
	tests := []struct {
		name       string
		generation int64
		status     apply.OctobaConfigStatus
		want       bool
	}{
		{
			name:       "current generation ready",
			generation: 2,
			status: apply.OctobaConfigStatus{
				ObservedGeneration: 2,
				Conditions: []apply.OctobaCondition{{
					Type:               "Ready",
					Status:             "True",
					ObservedGeneration: 2,
				}},
			},
			want: true,
		},
		{
			name:       "stale status generation",
			generation: 2,
			status: apply.OctobaConfigStatus{
				ObservedGeneration: 1,
				Conditions: []apply.OctobaCondition{{
					Type:               "Ready",
					Status:             "True",
					ObservedGeneration: 1,
				}},
			},
		},
		{
			name:       "stale condition generation",
			generation: 2,
			status: apply.OctobaConfigStatus{
				ObservedGeneration: 2,
				Conditions: []apply.OctobaCondition{{
					Type:               "Ready",
					Status:             "True",
					ObservedGeneration: 1,
				}},
			},
		},
		{
			name:       "ready false",
			generation: 2,
			status: apply.OctobaConfigStatus{
				ObservedGeneration: 2,
				Conditions: []apply.OctobaCondition{{
					Type:               "Ready",
					Status:             "False",
					ObservedGeneration: 2,
				}},
			},
		},
		{
			name:       "missing ready condition",
			generation: 2,
			status: apply.OctobaConfigStatus{
				ObservedGeneration: 2,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := renderedOctobaConfig(nil)
			config.SetGeneration(tt.generation)
			if got := octobaConfigReady(config, tt.status); got != tt.want {
				t.Errorf("octobaConfigReady() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWaitForOctobaConfigClearsStaleDecodeError(t *testing.T) {
	invalidStatus := renderedOctobaConfig(map[string]interface{}{
		"resume": "not-a-number",
	})

	t.Run("status", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		current := renderedOctobaConfig(map[string]interface{}{
			"consumer": "octoba-orders",
		})
		client, calls := staleDecodeErrorClient(invalidStatus, current, cancel)

		_, err := waitForOctobaConfigStatus(ctx, client, "orders", "orders", time.Minute)
		if err == nil {
			t.Fatal("waitForOctobaConfigStatus() error = nil, want an error")
		}
		if calls() < 2 {
			t.Fatalf("get calls = %d, want at least 2", calls())
		}
		if strings.Contains(err.Error(), "last decode error") {
			t.Errorf("waitForOctobaConfigStatus() error = %v, want current status instead of stale decode error", err)
		}
		if !strings.Contains(err.Error(), `consumer "octoba-orders"`) {
			t.Errorf("waitForOctobaConfigStatus() error = %v, want current status", err)
		}
	})

	t.Run("ready", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		current := renderedOctobaConfig(map[string]interface{}{
			"conditions": []interface{}{
				map[string]interface{}{"type": "Ready", "status": "False", "reason": "Reconciling"},
			},
		})
		client, calls := staleDecodeErrorClient(invalidStatus, current, cancel)

		_, err := waitForOctobaConfigReady(ctx, client, "orders", "orders", time.Minute)
		if err == nil {
			t.Fatal("waitForOctobaConfigReady() error = nil, want an error")
		}
		if calls() < 2 {
			t.Fatalf("get calls = %d, want at least 2", calls())
		}
		if strings.Contains(err.Error(), "last decode error") {
			t.Errorf("waitForOctobaConfigReady() error = %v, want current conditions instead of stale decode error", err)
		}
		if !strings.Contains(err.Error(), "Reconciling") {
			t.Errorf("waitForOctobaConfigReady() error = %v, want current conditions", err)
		}
	})
}

func staleDecodeErrorClient(
	invalid, current *unstructured.Unstructured,
	afterCurrent func(),
) (*dynamicfake.FakeDynamicClient, func() int) {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{octobaConfigResource: "OctobaConfigList"},
	)
	calls := 0
	client.PrependReactor("get", octobaConfigResource.Resource, func(ktesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, invalid, nil
		}
		afterCurrent()
		return true, current, nil
	})
	return client, func() int { return calls }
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
