package dispatcher

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReduceFilters(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		want     []string
	}{
		{
			name:     "empty",
			patterns: nil,
			want:     nil,
		},
		{
			name:     "empty set",
			patterns: []string{},
			want:     nil,
		},
		{
			name:     "single pattern",
			patterns: []string{"orders.created"},
			want:     []string{"orders.created"},
		},
		{
			name:     "duplicates",
			patterns: []string{"orders.created", "orders.created"},
			want:     []string{"orders.created"},
		},
		{
			name:     "broader wildcard covers a subject",
			patterns: []string{"orders.created", "orders.*"},
			want:     []string{"orders.*"},
		},
		{
			name:     "greater than covers a subject",
			patterns: []string{"orders.created", "orders.>"},
			want:     []string{"orders.>"},
		},
		{
			name:     "bare greater than covers everything",
			patterns: []string{"orders.created", ">"},
			want:     []string{">"},
		},
		{
			name:     "greater than covers a wildcard",
			patterns: []string{"orders.*", "orders.>"},
			want:     []string{"orders.>"},
		},
		{
			name:     "partial overlap stays",
			patterns: []string{"orders.*", "*.created"},
			want:     []string{"*.created", "orders.*"},
		},
		{
			name:     "sibling patterns stay",
			patterns: []string{"orders.created", "orders.shipped"},
			want:     []string{"orders.created", "orders.shipped"},
		},
		{
			name:     "empty pattern is dropped",
			patterns: []string{"", "orders.created"},
			want:     []string{"orders.created"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReduceFilters(tt.patterns)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("ReduceFilters(%v) = %v, want %v", tt.patterns, got, tt.want)
			}
		})
	}
}

func TestValidateFilters(t *testing.T) {
	tests := []struct {
		name           string
		filters        []string
		streamSubjects []string
		want           string
	}{
		{
			name:           "literal covered by a literal subject",
			filters:        []string{"orders.created"},
			streamSubjects: []string{"orders.created"},
		},
		{
			name:           "literal covered by a stream wildcard",
			filters:        []string{"orders.created"},
			streamSubjects: []string{"orders.*"},
		},
		{
			name:           "wildcard covered by a broader stream subject",
			filters:        []string{"orders.created.us"},
			streamSubjects: []string{"orders.>"},
		},
		{
			name:           "one of several stream subjects covers the filter",
			filters:        []string{"orders.created"},
			streamSubjects: []string{"billing.*", "orders.>"},
		},
		{
			name:           "bare greater than covers every filter",
			filters:        []string{"orders.created", "billing.*"},
			streamSubjects: []string{">"},
		},
		{
			name:           "no filters",
			streamSubjects: []string{">"},
		},
		{
			name:           "filter broader than the stream subject",
			filters:        []string{"orders.*"},
			streamSubjects: []string{"orders.created"},
			want:           "filter",
		},
		{
			name:           "different subject domain",
			filters:        []string{"billing.created"},
			streamSubjects: []string{"orders.>"},
			want:           "filter",
		},
		{
			name:    "no stream subjects",
			filters: []string{"orders.created"},
			want:    "filter",
		},
		{
			name:           "invalid filter pattern",
			filters:        []string{"orders..created"},
			streamSubjects: []string{">"},
			want:           "empty token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFilters(tt.filters, tt.streamSubjects)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("validateFilters() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("validateFilters() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestEarliestSequence(t *testing.T) {
	tests := []struct {
		name      string
		workflows map[string]WorkflowConfig
		want      uint64
	}{
		{
			name: "no patterns",
			want: 1,
		},
		{
			name: "single activation",
			workflows: map[string]WorkflowConfig{
				"orders": {Patterns: map[string]uint64{"orders.created": 40}},
			},
			want: 40,
		},
		{
			name: "zero activation clamps to one",
			workflows: map[string]WorkflowConfig{
				"orders": {Patterns: map[string]uint64{"orders.created": 0}},
			},
			want: 1,
		},
		{
			name: "zero activation with a larger one clamps to one",
			workflows: map[string]WorkflowConfig{
				"orders": {Patterns: map[string]uint64{"orders.created": 0, "orders.shipped": 5}},
			},
			want: 1,
		},
		{
			name: "lowest across workflows",
			workflows: map[string]WorkflowConfig{
				"orders":  {Patterns: map[string]uint64{"orders.created": 40}},
				"billing": {Patterns: map[string]uint64{"billing.created": 12}},
			},
			want: 12,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := Config{Workflows: tt.workflows}
			for range 100 {
				if got := earliestSequence(config); got != tt.want {
					t.Fatalf("earliestSequence() = %d, want %d", got, tt.want)
				}
			}
		})
	}
}

func TestConsumerName(t *testing.T) {
	first := testConfigMap("orders", "config-a", "")
	second := testConfigMap("orders", "config-b", "")
	third := first.DeepCopy()
	third.Labels[partOfLabel] = "another-repository"

	firstID, err := ConsumerName(first)
	if err != nil {
		t.Fatalf("ConsumerName() error = %v", err)
	}
	secondID, err := ConsumerName(second)
	if err != nil {
		t.Fatalf("ConsumerName() error = %v", err)
	}
	thirdID, err := ConsumerName(third)
	if err != nil {
		t.Fatalf("ConsumerName() error = %v", err)
	}

	if !strings.HasPrefix(firstID, ConsumerPrefix) {
		t.Errorf("ConsumerName() = %q, want prefix %q", firstID, ConsumerPrefix)
	}
	if firstID != ConsumerNameMust(t, first) {
		t.Errorf("ConsumerName() is not deterministic: %q", firstID)
	}
	if firstID == secondID {
		t.Errorf("two config names produced the same consumer name %q", firstID)
	}
	if firstID == thirdID {
		t.Errorf("two repositories produced the same consumer name %q", firstID)
	}
	for _, char := range firstID {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_", char) {
			t.Errorf("consumer name %q contains unsupported character %q", firstID, char)
		}
	}

	description, err := consumerDescription(first)
	if err != nil {
		t.Fatalf("consumerDescription() error = %v", err)
	}
	if description != "repository/config-a" {
		t.Errorf("consumerDescription() = %q, want repository/config-a", description)
	}
}

func TestConsumerNameErrors(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		want      string
	}{
		{
			name:      "nil ConfigMap",
			configMap: nil,
			want:      "nil",
		},
		{
			name:      "missing repository",
			configMap: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "orders"}},
			want:      partOfLabel,
		},
		{
			name: "missing config name",
			configMap: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:   "orders",
				Labels: map[string]string{partOfLabel: "repository"},
			}},
			want: instanceLabel,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ConsumerName(tt.configMap)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ConsumerName() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestReadConfig(t *testing.T) {
	configMap := testConfigMap("orders", "orders", `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 40
    deadLetter: orders.failed
`)

	config, err := readConfig(configMap)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	if config.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("Epoch = %q", config.Epoch)
	}
	workflow := config.Workflows["orders-created"]
	if workflow.Namespace != "orders" {
		t.Errorf("Namespace = %q, want orders", workflow.Namespace)
	}
	if workflow.Patterns["orders.created"] != 40 {
		t.Errorf("Patterns[orders.created] = %d, want 40", workflow.Patterns["orders.created"])
	}
	if workflow.DeadLetter != "orders.failed" {
		t.Errorf("DeadLetter = %q, want orders.failed", workflow.DeadLetter)
	}
}

func TestReadConfigErrors(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		want      string
	}{
		{
			name:      "nil ConfigMap",
			configMap: nil,
			want:      "nil",
		},
		{
			name:      "missing key",
			configMap: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "orders"}},
			want:      DispatcherConfigMapKey,
		},
		{
			name: "invalid YAML",
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "orders"},
				Data:       map[string]string{DispatcherConfigMapKey: "["},
			},
			want: "parse",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readConfig(tt.configMap)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("readConfig() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func ConsumerNameMust(t *testing.T, configMap *corev1.ConfigMap) string {
	t.Helper()

	name, err := ConsumerName(configMap)
	if err != nil {
		t.Fatalf("ConsumerName() error = %v", err)
	}
	return name
}

func testConfigMap(namespace, name, data string) *corev1.ConfigMap {
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				partOfLabel:    "repository",
				instanceLabel:  name,
				componentLabel: DispatcherComponent,
			},
			Annotations: map[string]string{
				repositoryAnnotation: "github.com/zon/orders",
			},
		},
	}
	if data != "" {
		configMap.Data = map[string]string{DispatcherConfigMapKey: data}
	}
	return configMap
}
