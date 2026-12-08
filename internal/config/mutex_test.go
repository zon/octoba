package config

import (
	"strings"
	"testing"
)

func TestLoadResolvesWorkflowMutex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
workflows:
  orders.created:
    command: [run]
    mutex: orders-deploy
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	mutex := set.Configs[0].Workflows["orders.created"].Mutex
	if mutex == nil || *mutex != "orders-deploy" {
		t.Errorf("mutex = %v, want orders-deploy", mutex)
	}
}

func TestLoadDefaultsWorkflowMutexToNone(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
workflows:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if mutex := set.Configs[0].Workflows["orders.created"].Mutex; mutex != nil {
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
			writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n    mutex: "+tt.value+"\n")

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "workflows.orders.created.mutex" {
				t.Errorf("error field = %q, want %q", configErr.Field, "workflows.orders.created.mutex")
			}
		})
	}
}
