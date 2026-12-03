package apply

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
)

func TestRenderDispatcherConfigMap(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
octobaNamespace: flows
image:
  repository: ghcr.io/zon/work
deadLetter:
  subject: orders.failed
  attempts: 3
workflows:
  orders.created:
    name: orders-created
    command: [run]
    subjects: [orders.new]
  orders.shipped:
    name: orders-shipped
    command: [ship]
    deadLetter:
      subject: orders.shipped-failed
      attempts: 2
`)

	created := cfg.Workflows["orders.created"].Name
	shipped := cfg.Workflows["orders.shipped"].Name
	configMap, err := RenderDispatcherConfigMap(cfg, renderTestIdentity(), DispatcherState{
		Epoch: "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{
			created: {
				"orders.new":     40,
				"orders.created": 101,
			},
			shipped: {
				"orders.shipped": 55,
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderDispatcherConfigMap() error = %v", err)
	}

	if want := "zon-orders-1a2b3c4d-orders-dispatcher"; configMap.Name != want {
		t.Errorf("Name = %q, want %q", configMap.Name, want)
	}
	if configMap.Namespace != cfg.OctobaNamespace {
		t.Errorf("Namespace = %q, want %q", configMap.Namespace, cfg.OctobaNamespace)
	}
	if got := configMap.Labels[ComponentLabel]; got != DispatcherComponent {
		t.Errorf("component label = %q, want %q", got, DispatcherComponent)
	}
	assertApplyIdentity(t, configMap.Labels, configMap.Annotations, cfg.Name)

	data, ok := configMap.Data[DispatcherConfigMapKey]
	if !ok {
		t.Fatalf("Data has no %q key: %v", DispatcherConfigMapKey, configMap.Data)
	}

	var rendered DispatcherConfig
	if err := yaml.Unmarshal([]byte(data), &rendered); err != nil {
		t.Fatalf("decode %s: %v\n%s", DispatcherConfigMapKey, err, data)
	}
	if rendered.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want 2026-12-02T12:00:00Z", rendered.Epoch)
	}

	createdEntry, ok := rendered.Workflows[created]
	if !ok {
		t.Fatalf("workflows has no %q entry: %v", created, rendered.Workflows)
	}
	if createdEntry.Namespace != "orders" {
		t.Errorf("%s namespace = %q, want orders", created, createdEntry.Namespace)
	}
	if createdEntry.DeadLetter != "orders.failed" {
		t.Errorf("%s dead letter = %q, want orders.failed", created, createdEntry.DeadLetter)
	}
	if got := createdEntry.Patterns["orders.created"]; got != 101 {
		t.Errorf("%s pattern orders.created sequence = %d, want 101", created, got)
	}
	if got := createdEntry.Patterns["orders.new"]; got != 40 {
		t.Errorf("%s pattern orders.new sequence = %d, want 40", created, got)
	}

	shippedEntry, ok := rendered.Workflows[shipped]
	if !ok {
		t.Fatalf("workflows has no %q entry: %v", shipped, rendered.Workflows)
	}
	if shippedEntry.DeadLetter != "orders.shipped-failed" {
		t.Errorf("%s dead letter = %q, want orders.shipped-failed", shipped, shippedEntry.DeadLetter)
	}
	if got := shippedEntry.Patterns["orders.shipped"]; got != 55 {
		t.Errorf("%s pattern orders.shipped sequence = %d, want 55", shipped, got)
	}
}

func TestRenderDispatcherConfigMapWithoutDeadLetter(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
`)

	name := cfg.Workflows["orders.created"].Name
	configMap, err := RenderDispatcherConfigMap(cfg, renderTestIdentity(), DispatcherState{
		Epoch:     "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{name: {"orders.created": 7}},
	})
	if err != nil {
		t.Fatalf("RenderDispatcherConfigMap() error = %v", err)
	}

	var rendered DispatcherConfig
	if err := yaml.Unmarshal([]byte(configMap.Data[DispatcherConfigMapKey]), &rendered); err != nil {
		t.Fatalf("decode %s: %v", DispatcherConfigMapKey, err)
	}
	if got := rendered.Workflows[name].DeadLetter; got != "" {
		t.Errorf("dead letter = %q, want it omitted", got)
	}
}

func TestRenderDispatcherConfigMapRejectsOversizedConfig(t *testing.T) {
	workflow := &config.Workflow{Name: "orders-created"}
	patterns := make(map[string]uint64, 50000)
	for index := 0; index < 50000; index++ {
		pattern := fmt.Sprintf("orders.item%05d", index)
		workflow.Subjects = append(workflow.Subjects, pattern)
		patterns[pattern] = uint64(index + 1)
	}
	cfg := &config.Config{
		File:            ".octoba/orders.yaml",
		Name:            "orders",
		Namespace:       "orders",
		OctobaNamespace: "octoba",
		Workflows:       map[string]*config.Workflow{"orders.created": workflow},
	}

	configMap, err := RenderDispatcherConfigMap(cfg, renderTestIdentity(), DispatcherState{
		Epoch:     "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{workflow.Name: patterns},
	})

	if err == nil {
		t.Fatal("RenderDispatcherConfigMap() error = nil, want an error")
	}
	if configMap != nil {
		t.Errorf("RenderDispatcherConfigMap() = %+v, want nil", configMap)
	}
	for _, part := range []string{cfg.File, "split", ".octoba/*.yaml"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func TestRenderDispatcherConfigMapRejectsMissingConfig(t *testing.T) {
	configMap, err := RenderDispatcherConfigMap(nil, renderTestIdentity(), DispatcherState{})

	if err == nil || !strings.Contains(err.Error(), "config") {
		t.Fatalf("RenderDispatcherConfigMap() error = %v, want it to name the config", err)
	}
	if configMap != nil {
		t.Errorf("RenderDispatcherConfigMap() = %+v, want nil", configMap)
	}
}

func TestRenderDispatcherConfigMapName(t *testing.T) {
	if got := RenderDispatcherConfigMapName("zon-orders-1a2b3c4d", "orders"); got != "zon-orders-1a2b3c4d-orders-dispatcher" {
		t.Errorf("RenderDispatcherConfigMapName() = %q", got)
	}

	identifier := strings.Repeat("a", 63)
	first := RenderDispatcherConfigMapName(identifier, strings.Repeat("b", 63))
	second := RenderDispatcherConfigMapName(identifier, strings.Repeat("c", 63))

	if len(first) > 63 {
		t.Errorf("name = %q, length %d, want at most 63", first, len(first))
	}
	if first != RenderDispatcherConfigMapName(identifier, strings.Repeat("b", 63)) {
		t.Errorf("name is not deterministic: %q", first)
	}
	if first == second {
		t.Errorf("two config names produced the same dispatcher ConfigMap name %q", first)
	}
}
