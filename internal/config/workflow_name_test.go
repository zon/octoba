package config

import (
	"errors"
	"strings"
	"testing"
)

func TestLoadNormalizesWorkflowName(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "lowercase and separators", raw: "Orders_Created!", want: "orders-created"},
		{name: "leading and trailing separators", raw: "__Orders.Created__", want: "orders-created"},
		{name: "already normalized", raw: "orders-created", want: "orders-created"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n    name: "+tt.raw+"\n")

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got := set.Configs[0].Workflows["orders.created"].Name; got != tt.want {
				t.Errorf("workflow name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadAcceptsWorkflowNameAtLabelLimit(t *testing.T) {
	root := t.TempDir()
	name := strings.Repeat("a", 63) + "!"
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n    name: "+name+"\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := len(set.Configs[0].Workflows["orders.created"].Name); got != 63 {
		t.Errorf("workflow name length = %d, want 63", got)
	}
}

func TestLoadRejectsInvalidWorkflowName(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		contains string
	}{
		{name: "beyond the label limit", value: strings.Repeat("a", 64), contains: "63"},
		{name: "empty after normalization", value: "___", contains: "empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n    name: "+tt.value+"\n")

			_, err := Load(root)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.File != ".octoba/orders.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/orders.yaml")
			}
			if configErr.Field != "workflows.orders.created.name" {
				t.Errorf("error field = %q, want %q", configErr.Field, "workflows.orders.created.name")
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error %q does not contain %q", err, tt.contains)
			}
		})
	}
}

func TestLoadDefaultsWorkflowName(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  orders.created:\n    command: [run]\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := set.Configs[0].Workflows["orders.created"].Name; got != "orders-orders-created" {
		t.Errorf("workflow name = %q, want %q", got, "orders-orders-created")
	}
}

func TestLoadTruncatesLongDefaultWorkflowName(t *testing.T) {
	root := t.TempDir()
	patternA := strings.Repeat("b", 70) + "a"
	patternB := strings.Repeat("b", 70) + "b"
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\nworkflows:\n  "+patternA+": {command: [run]}\n  "+patternB+": {command: [run]}\n")

	first, err := Load(root)
	if err != nil {
		t.Fatalf("first Load() error = %v", err)
	}
	second, err := Load(root)
	if err != nil {
		t.Fatalf("second Load() error = %v", err)
	}

	nameA := first.Configs[0].Workflows[patternA].Name
	nameB := first.Configs[0].Workflows[patternB].Name
	if len(nameA) > 63 {
		t.Errorf("workflow name length = %d, want at most 63", len(nameA))
	}
	if nameA != second.Configs[0].Workflows[patternA].Name {
		t.Errorf("workflow name is not stable across loads: %q then %q", nameA, second.Configs[0].Workflows[patternA].Name)
	}
	if nameA == nameB {
		t.Errorf("different raw names produced the same workflow name %q", nameA)
	}
}

func TestLoadRejectsWorkflowNameCollision(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantFile  string
		wantField string
	}{
		{
			name: "explicit names in one file",
			files: map[string]string{
				".octoba/orders.yaml": "namespace: shop\nworkflows:\n  orders.created: {command: [run], name: Shared}\n  orders.shipped: {command: [run], name: SHARED}\n",
			},
			wantFile:  ".octoba/orders.yaml",
			wantField: "workflows.orders.shipped.name",
		},
		{
			name: "explicit name collides with a default",
			files: map[string]string{
				".octoba/orders.yaml": "namespace: shop\nworkflows:\n  orders.created: {command: [run]}\n",
				".octoba/other.yaml":  "namespace: shop\nworkflows:\n  orders.created: {command: [run], name: orders-orders-created}\n",
			},
			wantFile:  ".octoba/other.yaml",
			wantField: "workflows.orders.created.name",
		},
		{
			name: "defaults collide after normalization",
			files: map[string]string{
				".octoba/orders-a.yaml": "namespace: shop\nworkflows:\n  created: {command: [run]}\n",
				".octoba/orders_a.yaml": "namespace: shop\nworkflows:\n  created: {command: [run]}\n",
			},
			wantFile:  ".octoba/orders_a.yaml",
			wantField: "workflows.created.name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, contents := range tt.files {
				writeFile(t, root, name, contents)
			}

			_, err := Load(root)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.File != tt.wantFile {
				t.Errorf("error file = %q, want %q", configErr.File, tt.wantFile)
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), "set an explicit name") {
				t.Errorf("error %q does not tell the user to set an explicit name", err)
			}
		})
	}
}

func FuzzNormalizeWorkflowName(f *testing.F) {
	f.Add("Orders_Created!")
	f.Add("")
	f.Add("___")
	f.Add("orders.created")
	f.Add(strings.Repeat("a", 70))

	f.Fuzz(func(t *testing.T, value string) {
		name := normalizeWorkflowName(value)

		if normalized := normalizeWorkflowName(name); normalized != name {
			t.Errorf("normalizeWorkflowName(%q) = %q is not stable, got %q", name, name, normalized)
		}
		if name != strings.Trim(name, "-") {
			t.Errorf("normalizeWorkflowName(%q) = %q has a leading or trailing -", value, name)
		}
		for _, char := range name {
			if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' {
				continue
			}
			t.Errorf("normalizeWorkflowName(%q) = %q contains %q", value, name, char)
		}

		explicit, err := explicitWorkflowName(".octoba/fuzz.yaml", "subject", value)
		invalid := name == "" || len(name) > maxWorkflowNameLength
		if invalid {
			if err == nil {
				t.Errorf("explicitWorkflowName(%q) error = nil, want an error for %q", value, name)
			}
			return
		}
		if err != nil {
			t.Errorf("explicitWorkflowName(%q) error = %v, want nil for %q", value, err, name)
			return
		}
		if explicit != name {
			t.Errorf("explicitWorkflowName(%q) = %q, want %q", value, explicit, name)
		}
	})
}
