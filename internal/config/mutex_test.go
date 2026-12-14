package config

import (
	"strings"
	"testing"
)

func TestLoadResolvesWorkflowMutex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    mutex: orders-deploy
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	mutex := set.Configs[0].Triggers["orders.created"].Mutex
	if mutex == nil || *mutex != "orders-deploy" {
		t.Errorf("mutex = %v, want orders-deploy", mutex)
	}
}

func TestLoadResolvesBooleanWorkflowMutexToConfigName(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    mutex: true
  orders.shipped:
    name: Ship Orders
    command: [run]
    mutex: true
schedule:
  "@hourly":
    command: [run]
    mutex: true
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	trigger := set.Configs[0].Triggers["orders.created"]
	if trigger.Mutex == nil || *trigger.Mutex != "orders-created" {
		t.Errorf("trigger mutex = %v, want orders-created", trigger.Mutex)
	}
	named := set.Configs[0].Triggers["orders.shipped"]
	if named.Mutex == nil || *named.Mutex != "ship-orders" {
		t.Errorf("named trigger mutex = %v, want ship-orders", named.Mutex)
	}
	schedule := set.Configs[0].Schedule["@hourly"]
	if schedule.Mutex == nil || *schedule.Mutex != "schedule-hourly" {
		t.Errorf("schedule mutex = %v, want schedule-hourly", schedule.Mutex)
	}
}

func TestResolveNamesKeepsBooleanWorkflowMutexConfigName(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  dependencies.update:
    name: find-outdated-dependencies
    command: [run]
    mutex: true
  orders.created:
    command: [run]
    mutex: true
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := set.Configs[0].ResolveNames("zon-octoba-1a2b3c4d"); err != nil {
		t.Fatalf("ResolveNames() error = %v", err)
	}
	named := set.Configs[0].Triggers["dependencies.update"]
	if named.Mutex == nil || *named.Mutex != "find-outdated-dependencies" {
		t.Errorf("named mutex = %v, want find-outdated-dependencies", named.Mutex)
	}
	workflow := set.Configs[0].Triggers["orders.created"]
	if workflow.Mutex == nil || *workflow.Mutex != "orders-created" {
		t.Errorf("mutex = %v, want orders-created", workflow.Mutex)
	}
}

func TestLoadBooleanFalseWorkflowMutexUsesNoMutex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    mutex: false
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if mutex := set.Configs[0].Triggers["orders.created"].Mutex; mutex != nil {
		t.Errorf("mutex = %q, want none", *mutex)
	}
}

func TestLoadRejectsNonScalarWorkflowMutex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
    mutex: [orders]
`)

	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), "mutex") {
		t.Fatalf("Load() error = %v, want a mutex type error", err)
	}
}

func TestLoadDefaultsWorkflowMutexToNone(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if mutex := set.Configs[0].Triggers["orders.created"].Mutex; mutex != nil {
		t.Errorf("mutex = %q, want none", *mutex)
	}
}

func TestLoadRejectsInvalidWorkflowMutex(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "empty", value: `""`},
		{name: "uppercase", value: `Orders`},
		{name: "space", value: `orders deploy`},
		{name: "too long", value: strings.Repeat("a", 64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\ntriggers:\n  orders.created:\n    command: [run]\n    mutex: "+tt.value+"\n")

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "triggers.orders.created.mutex" {
				t.Errorf("error field = %q, want %q", configErr.Field, "triggers.orders.created.mutex")
			}
		})
	}
}
