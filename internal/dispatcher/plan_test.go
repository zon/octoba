package dispatcher

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildPlan(t *testing.T) {
	first := testConfigMap("octoba", "orders-dispatcher", `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 40
      orders.*: 20
`)
	first.Labels[partOfLabel] = "repository"
	first.Labels[instanceLabel] = "orders"

	second := testConfigMap("octoba", "billing-dispatcher", `
epoch: "2026-12-02T12:00:00Z"
workflows:
  billing-created:
    namespace: billing
    patterns:
      billing.created: 7
`)
	second.Labels[partOfLabel] = "repository"
	second.Labels[instanceLabel] = "billing"

	plan := BuildPlan([]*corev1.ConfigMap{second, first})
	if len(plan.Failures) != 0 {
		t.Fatalf("BuildPlan() failures = %v, want none", plan.Failures)
	}
	if len(plan.Operations) != 2 {
		t.Fatalf("BuildPlan() has %d operations, want 2", len(plan.Operations))
	}

	if plan.Operations[0].ConfigMap != "octoba/billing-dispatcher" {
		t.Errorf("first ConfigMap = %q, want octoba/billing-dispatcher", plan.Operations[0].ConfigMap)
	}
	if plan.Operations[1].ConfigMap != "octoba/orders-dispatcher" {
		t.Errorf("second ConfigMap = %q, want octoba/orders-dispatcher", plan.Operations[1].ConfigMap)
	}

	orders := plan.Operations[1].Consumer
	if len(orders.Filters) != 1 || orders.Filters[0] != "orders.*" {
		t.Errorf("orders filters = %v, want [orders.*]", orders.Filters)
	}
	if orders.StartSequence != 20 {
		t.Errorf("orders start sequence = %d, want 20", orders.StartSequence)
	}
	if orders.Name != ConsumerNameMust(t, first) {
		t.Errorf("orders consumer name = %q, want %q", orders.Name, ConsumerNameMust(t, first))
	}
	if orders.Description != "repository/orders" {
		t.Errorf("orders description = %q, want repository/orders", orders.Description)
	}
}

func TestBuildPlanRecordsFailureWithoutStoppingOtherConfigs(t *testing.T) {
	bad := testConfigMap("octoba", "bad-dispatcher", "[")
	bad.Labels[partOfLabel] = "repository"
	bad.Labels[instanceLabel] = "bad"

	good := testConfigMap("octoba", "good-dispatcher", `
workflows:
  good:
    patterns:
      good.created: 1
`)
	good.Labels[partOfLabel] = "repository"
	good.Labels[instanceLabel] = "good"

	plan := BuildPlan([]*corev1.ConfigMap{bad, good})
	if len(plan.Failures) != 1 {
		t.Fatalf("BuildPlan() has %d failures, want 1: %v", len(plan.Failures), plan.Failures)
	}
	if plan.Failures[0].ConfigMap != "octoba/bad-dispatcher" {
		t.Errorf("failure ConfigMap = %q, want octoba/bad-dispatcher", plan.Failures[0].ConfigMap)
	}
	if !strings.Contains(plan.Failures[0].Err.Error(), "parse") {
		t.Errorf("failure = %v, want a parse error", plan.Failures[0].Err)
	}
	if len(plan.Operations) != 1 {
		t.Fatalf("BuildPlan() has %d operations, want 1", len(plan.Operations))
	}
	if plan.Operations[0].ConfigMap != "octoba/good-dispatcher" {
		t.Errorf("operation ConfigMap = %q, want octoba/good-dispatcher", plan.Operations[0].ConfigMap)
	}
}

func TestBuildPlanErrors(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		want      string
	}{
		{
			name: "missing component",
			configMap: func() *corev1.ConfigMap {
				configMap := testConfigMap("octoba", "orders", "workflows: {}")
				delete(configMap.Labels, componentLabel)
				return configMap
			}(),
			want: componentLabel,
		},
		{
			name: "missing repository",
			configMap: func() *corev1.ConfigMap {
				configMap := testConfigMap("octoba", "orders", "workflows: {}")
				delete(configMap.Labels, partOfLabel)
				return configMap
			}(),
			want: partOfLabel,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := BuildPlan([]*corev1.ConfigMap{tt.configMap})
			if len(plan.Failures) != 1 {
				t.Fatalf("BuildPlan() has %d failures, want 1", len(plan.Failures))
			}
			if !strings.Contains(plan.Failures[0].Err.Error(), tt.want) {
				t.Errorf("failure = %v, want it to contain %q", plan.Failures[0].Err, tt.want)
			}
			if len(plan.Operations) != 0 {
				t.Errorf("BuildPlan() has %d operations, want none", len(plan.Operations))
			}
		})
	}
}

func TestBuildPlanSkipsConfigMapWithoutPatterns(t *testing.T) {
	configMap := testConfigMap("octoba", "orders", "workflows: {}")
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	plan := BuildPlan([]*corev1.ConfigMap{configMap})
	if len(plan.Failures) != 0 {
		t.Fatalf("BuildPlan() failures = %v, want none", plan.Failures)
	}
	if len(plan.Operations) != 0 {
		t.Fatalf("BuildPlan() has %d operations, want none", len(plan.Operations))
	}
}

func TestBuildCleanupPlanDeletesResourcesForConfigMapWithoutPatterns(t *testing.T) {
	configMap := testConfigMap("octoba", "orders", "workflows: {}")
	name := ConsumerNameMust(t, configMap)
	stateConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name + stateConfigMapSuffix,
			Namespace: "octoba",
			Labels:    map[string]string{componentLabel: StateComponent},
		},
	}
	plan := BuildCleanupPlan(CleanupInput{
		ConfigMaps: []*corev1.ConfigMap{configMap},
		States:     []*corev1.ConfigMap{stateConfigMap},
		Consumers:  []string{name},
	})
	if len(plan.Operations) != 2 {
		t.Fatalf("BuildCleanupPlan() has %d operations, want 2: %+v", len(plan.Operations), plan.Operations)
	}
	if plan.Operations[0].Action != ActionDeleteConsumer || plan.Operations[0].Consumer.Name != name {
		t.Errorf("first operation = %+v, want delete consumer %q", plan.Operations[0], name)
	}
	if plan.Operations[1].Action != ActionDeleteState || plan.Operations[1].StateConfigMap != stateConfigMap {
		t.Errorf("second operation = %+v, want delete state for %q", plan.Operations[1], name)
	}
}

func TestBuildCleanupPlanKeepsResourcesWhenConfigMapCannotBeIdentified(t *testing.T) {
	configMap := testConfigMap("octoba", "orders", "workflows: {}")
	name := ConsumerNameMust(t, configMap)
	delete(configMap.Labels, partOfLabel)
	stateConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name + stateConfigMapSuffix,
			Namespace: "octoba",
			Labels:    map[string]string{componentLabel: StateComponent},
		},
	}
	plan := BuildCleanupPlan(CleanupInput{
		ConfigMaps: []*corev1.ConfigMap{configMap},
		States:     []*corev1.ConfigMap{stateConfigMap},
		Consumers:  []string{name},
	})
	if len(plan.Operations) != 0 {
		t.Fatalf("BuildCleanupPlan() has %d operations, want none: %+v", len(plan.Operations), plan.Operations)
	}
	if len(plan.Failures) != 1 {
		t.Fatalf("BuildCleanupPlan() has %d failures, want 1: %v", len(plan.Failures), plan.Failures)
	}
	if plan.Failures[0].ConfigMap != "octoba/orders" {
		t.Errorf("failure ConfigMap = %q, want octoba/orders", plan.Failures[0].ConfigMap)
	}
	if !strings.Contains(plan.Failures[0].Err.Error(), partOfLabel) {
		t.Errorf("failure = %v, want a %s error", plan.Failures[0].Err, partOfLabel)
	}
}

func TestBuildCleanupPlanKeepsResourcesForUnreadableConfigMap(t *testing.T) {
	configMap := testConfigMap("octoba", "orders", "[")
	name := ConsumerNameMust(t, configMap)
	stateConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name + stateConfigMapSuffix,
			Namespace: "octoba",
			Labels:    map[string]string{componentLabel: StateComponent},
		},
	}
	plan := BuildCleanupPlan(CleanupInput{
		ConfigMaps: []*corev1.ConfigMap{configMap},
		States:     []*corev1.ConfigMap{stateConfigMap},
		Consumers:  []string{name},
	})
	if len(plan.Operations) != 0 {
		t.Fatalf("BuildCleanupPlan() has %d operations, want none: %+v", len(plan.Operations), plan.Operations)
	}
}

func TestBuildPlanClampsStartSequenceToOne(t *testing.T) {
	configMap := testConfigMap("octoba", "orders", `
workflows:
  orders-created:
    patterns:
      orders.created: 0
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	plan := BuildPlan([]*corev1.ConfigMap{configMap})
	if len(plan.Operations) != 1 {
		t.Fatalf("BuildPlan() has %d operations, want 1", len(plan.Operations))
	}
	if plan.Operations[0].Consumer.StartSequence != 1 {
		t.Errorf("start sequence = %d, want 1", plan.Operations[0].Consumer.StartSequence)
	}
}

func TestSameStrings(t *testing.T) {
	tests := []struct {
		name  string
		left  []string
		right []string
		want  bool
	}{
		{name: "equal order", left: []string{"a", "b"}, right: []string{"a", "b"}, want: true},
		{name: "different order", left: []string{"a", "b"}, right: []string{"b", "a"}, want: true},
		{name: "different duplicates", left: []string{"a", "b"}, right: []string{"a", "a"}, want: false},
		{name: "different length", left: []string{"a"}, right: []string{"a", "a"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sameStrings(tt.left, tt.right); got != tt.want {
				t.Errorf("sameStrings(%v, %v) = %v, want %v", tt.left, tt.right, got, tt.want)
			}
		})
	}
}
