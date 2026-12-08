package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/subjects"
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
		{
			name: "invalid YAML",
			files: map[string]string{
				".octoba/broken.yaml": "namespace: [unclosed\n",
			},
			wantFile: ".octoba/broken.yaml",
			contains: []string{"parse config"},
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

func FuzzLoadConfig(f *testing.F) {
	f.Add([]byte("workflows:\n  orders.created:\n    command: [run]\n"))
	f.Add([]byte("deadLetter: failures.orders\nworkflows:\n  \"orders.*\":\n    command: [run]\n    out: [review.created]\n"))
	f.Add([]byte("image: {repository: registry/orders}\nworkflows:\n  orders.created:\n    command: [run]\n    ttl: 24h\n    deadLetter: null\n"))
	f.Add([]byte("workflows: [\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		root := t.TempDir()
		writeFile(t, root, ".octoba/fuzz.yaml", "namespace: shop\n"+string(data))

		set, err := Load(root)
		if err != nil {
			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.File == "" {
				t.Fatalf("Load() error %q does not name the config file", err)
			}
			return
		}

		requireValidLoadedSet(t, set)
	})
}

func requireValidLoadedSet(t *testing.T, set *Set) {
	t.Helper()

	if set == nil {
		t.Fatal("Load() set = nil")
	}
	if set.OctobaNamespace == "" {
		t.Error("set octobaNamespace is empty")
	}

	for _, config := range set.Configs {
		if config == nil {
			t.Fatal("config = nil")
		}
		if config.Namespace == "" {
			t.Errorf("%s: namespace is empty", config.File)
		}
		if config.OctobaNamespace != set.OctobaNamespace {
			t.Errorf("%s: octobaNamespace = %q, want %q", config.File, config.OctobaNamespace, set.OctobaNamespace)
		}
		for pattern, workflow := range config.Workflows {
			requireValidWorkflow(t, config.File, pattern, workflow)
		}
	}
}

func requireValidWorkflow(t *testing.T, file, pattern string, workflow *Workflow) {
	t.Helper()

	if workflow == nil {
		t.Fatalf("%s: workflow %q is nil", file, pattern)
	}
	if workflow.Name == "" {
		t.Errorf("%s: workflow %q name is empty", file, pattern)
	}
	if len(workflow.Name) > maxWorkflowNameLength {
		t.Errorf("%s: workflow %q name %q is longer than %d", file, pattern, workflow.Name, maxWorkflowNameLength)
	}
	if normalized := normalizeWorkflowName(workflow.Name); normalized != workflow.Name {
		t.Errorf("%s: workflow %q name %q is not normalized", file, pattern, workflow.Name)
	}
	hasCommand := len(workflow.Command) > 0 && strings.TrimSpace(workflow.Command[0]) != ""
	hasPrompt := workflow.Prompt != ""
	if hasCommand == hasPrompt {
		t.Errorf("%s: workflow %q must set exactly one of command and prompt", file, pattern)
	}
	if hasPrompt && len(workflow.Args) > 0 {
		t.Errorf("%s: workflow %q sets args with prompt", file, pattern)
	}
	if !slices.Contains(workflow.Subjects, pattern) {
		t.Errorf("%s: workflow %q subjects %v do not include %q", file, pattern, workflow.Subjects, pattern)
	}
	if deduplicated := subjects.AddPattern(workflow.Subjects, pattern); len(deduplicated) != len(workflow.Subjects) {
		t.Errorf("%s: workflow %q subjects %v contain duplicates", file, pattern, workflow.Subjects)
	}
	if workflow.DeadLetter != nil {
		if workflow.DeadLetter.Subject == "" {
			t.Errorf("%s: workflow %q dead-letter subject is empty", file, pattern)
		}
		if workflow.DeadLetter.Attempts < 1 {
			t.Errorf("%s: workflow %q dead-letter attempts = %d, want at least 1", file, pattern, workflow.DeadLetter.Attempts)
		}
	}
	requireValidOutputs(t, file, pattern, workflow.Out)
}

func requireValidOutputs(t *testing.T, file, pattern string, outputs []Output) {
	t.Helper()

	envs := make(map[string]struct{}, len(outputs))
	files := make(map[string]struct{}, len(outputs))
	for index, output := range outputs {
		if output.Subject == "" {
			t.Errorf("%s: workflow %q output %d subject is empty", file, pattern, index)
		}
		if output.Env == "" {
			t.Errorf("%s: workflow %q output %d environment variable is empty", file, pattern, index)
		}
		if output.File == "" {
			t.Errorf("%s: workflow %q output %d file path is empty", file, pattern, index)
		}
		if _, ok := envs[output.Env]; ok {
			t.Errorf("%s: workflow %q outputs repeat environment variable %q", file, pattern, output.Env)
		}
		if _, ok := files[output.File]; ok {
			t.Errorf("%s: workflow %q outputs repeat file path %q", file, pattern, output.File)
		}
		envs[output.Env] = struct{}{}
		files[output.File] = struct{}{}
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
