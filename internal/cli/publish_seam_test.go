//go:build seam

package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/publish"
)

func TestPublishCommandWritesOutputFile(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "orders-created.json")
	configPath := writePublishConfig(t, outputPath)
	inputPath := writeValidateFile(t, "order.json", `{"order":123}`)
	stubPublishConfig(t, configPath, nil)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish", "orders.created", inputPath}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if string(data) != `{"order":123}` {
		t.Errorf("output file = %q, want the file content", data)
	}
}

func TestPublishCommandReadsStandardInput(t *testing.T) {
	configPath := writePublishConfig(t, filepath.Join(t.TempDir(), "orders-created.json"))

	original := runPublish
	t.Cleanup(func() { runPublish = original })

	var got publish.Args
	runPublish = func(args publish.Args, runtime publish.Runtime) error {
		got = args
		runtime.ConfigPath = configPath
		runtime.Stdin = strings.NewReader(`{"order":123}`)
		return publish.Run(args, runtime)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish", "orders.created"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := publish.Args{Subject: "orders.created"}
	if got != want {
		t.Errorf("Args = %+v, want %+v", got, want)
	}
}

func TestPublishCommandFailuresExitOne(t *testing.T) {
	validPath := writeValidateFile(t, "order.json", `{"order":123}`)
	invalidPath := writeValidateFile(t, "invalid.json", `{"order":`)

	tests := []struct {
		name       string
		args       []string
		config     string
		missingCfg bool
		want       []string
	}{
		{
			name:   "wildcard subject",
			args:   []string{"publish", "orders.*", validPath},
			config: validateWorkConfig,
			want:   []string{"orders.*", "literal"},
		},
		{
			name:   "unexpected subject",
			args:   []string{"publish", "orders.deleted", validPath},
			config: validateWorkConfig,
			want:   []string{"orders.deleted", "output"},
		},
		{
			name:   "invalid JSON",
			args:   []string{"publish", "orders.created", invalidPath},
			config: validateWorkConfig,
			want:   []string{invalidPath, "JSON"},
		},
		{
			name:       "missing work ConfigMap",
			args:       []string{"publish", "orders.created", validPath},
			missingCfg: true,
			want:       []string{"work ConfigMap"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writeValidateConfig(t, tt.config)
			if tt.missingCfg {
				configPath = filepath.Join(t.TempDir(), "missing.yaml")
			}
			stubPublishConfig(t, configPath, nil)

			var stdout, stderr bytes.Buffer
			code := Run(tt.args, &stdout, &stderr)

			if code != 1 {
				t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr does not contain %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

func TestPublishCommandMissingSubjectExitOne(t *testing.T) {
	stubPublishConfig(t, writeValidateConfig(t, validateWorkConfig), nil)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish"}, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
}

func writePublishConfig(t *testing.T, outputPath string) string {
	t.Helper()

	return writeValidateConfig(t, fmt.Sprintf(`
command: [run]
out:
  - subject: orders.created
    file: %q
`, outputPath))
}

func stubPublishConfig(t *testing.T, configPath string, stdin io.Reader) {
	t.Helper()

	original := runPublish
	t.Cleanup(func() { runPublish = original })

	runPublish = func(args publish.Args, runtime publish.Runtime) error {
		runtime.ConfigPath = configPath
		if stdin != nil {
			runtime.Stdin = stdin
		}
		return publish.Run(args, runtime)
	}
}
