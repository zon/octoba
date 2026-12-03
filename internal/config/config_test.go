package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDiscoversConfigFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\noctobaNamespace: system\n")
	writeFile(t, root, ".octoba/billing.yaml", "namespace: money\noctobaNamespace: system\n")
	writeFile(t, root, ".octoba/notes.txt", "namespace: ignored\n")
	writeFile(t, root, ".octoba/nested/extra.yaml", "namespace: nested\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	var names []string
	for _, config := range set.Configs {
		names = append(names, config.Name)
	}
	want := []string{"billing", "orders"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("config names = %v, want %v", names, want)
	}

	if set.OctobaNamespace != "system" {
		t.Errorf("OctobaNamespace = %q, want %q", set.OctobaNamespace, "system")
	}
	if got := set.Configs[0].Namespace; got != "money" {
		t.Errorf("billing namespace = %q, want %q", got, "money")
	}
	if got := set.Configs[0].OctobaNamespace; got != "system" {
		t.Errorf("billing octobaNamespace = %q, want %q", got, "system")
	}
	if got := set.Configs[1].Namespace; got != "shop" {
		t.Errorf("orders namespace = %q, want %q", got, "shop")
	}
	if got := set.Configs[1].OctobaNamespace; got != "system" {
		t.Errorf("orders octobaNamespace = %q, want %q", got, "system")
	}
}

func TestLoadDefaultsOctobaNamespace(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", "namespace: shop\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := set.Configs[0].OctobaNamespace; got != DefaultOctobaNamespace {
		t.Errorf("octobaNamespace = %q, want %q", got, DefaultOctobaNamespace)
	}
	if got := set.OctobaNamespace; got != DefaultOctobaNamespace {
		t.Errorf("set octobaNamespace = %q, want %q", got, DefaultOctobaNamespace)
	}
}

func TestLoadAcceptsConfigNameAtLabelLimit(t *testing.T) {
	root := t.TempDir()
	name := strings.Repeat("a", 63) + ".yaml"
	writeFile(t, root, filepath.Join(".octoba", name), "namespace: shop\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := len(set.Configs[0].Name); got != 63 {
		t.Errorf("config name length = %d, want 63", got)
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	longName := strings.Repeat("a", 64) + ".yaml"

	tests := []struct {
		name      string
		files     map[string]string
		wantFile  string
		wantField string
		contains  []string
	}{
		{
			name: "missing namespace",
			files: map[string]string{
				".octoba/missing.yaml": "octobaNamespace: custom\n",
			},
			wantFile:  ".octoba/missing.yaml",
			wantField: "namespace",
			contains:  []string{"required"},
		},
		{
			name: "config name exceeds label limit",
			files: map[string]string{
				filepath.Join(".octoba", longName): "namespace: shop\n",
			},
			wantFile:  filepath.Join(".octoba", longName),
			wantField: "name",
			contains:  []string{"63"},
		},
		{
			name: "conflicting octoba namespaces",
			files: map[string]string{
				".octoba/first.yaml":  "namespace: shop\noctobaNamespace: one\n",
				".octoba/second.yaml": "namespace: shop\noctobaNamespace: two\n",
			},
			wantFile:  ".octoba/second.yaml",
			wantField: "octobaNamespace",
			contains:  []string{"one", "two"},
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
			for _, value := range tt.contains {
				if !strings.Contains(err.Error(), value) {
					t.Errorf("error %q does not contain %q", err, value)
				}
			}
		})
	}
}

func writeFile(t *testing.T, root, name, contents string) {
	t.Helper()

	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}
