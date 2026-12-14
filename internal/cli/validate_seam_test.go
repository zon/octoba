//go:build seam

package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/validate"
)

const validateWorkConfig = `
command: [run]
out:
  - subject: orders.created
`

func TestValidateCommandValidFile(t *testing.T) {
	path := writeValidateFile(t, "order.json", `{"order":123}`)
	t.Setenv(bootstrap.EnvNATSMaxPayload, "")
	stubValidateConfig(t, writeValidateConfig(t, validateWorkConfig), nil)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"validate", "orders.created", path}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
}

func TestValidateCommandValidStandardInput(t *testing.T) {
	t.Setenv(bootstrap.EnvNATSMaxPayload, "")

	original := runValidate
	t.Cleanup(func() { runValidate = original })

	var got validate.Args
	stubRunValidate(t, writeValidateConfig(t, validateWorkConfig), func(args validate.Args, runtime validate.Runtime) error {
		got = args
		runtime.Stdin = strings.NewReader(`{"order":123}`)
		return validate.Run(args, runtime)
	})

	var stdout, stderr bytes.Buffer
	code := Run([]string{"validate", "orders.created", "-"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := validate.Args{Subject: "orders.created", File: "-"}
	if got != want {
		t.Errorf("Args = %+v, want %+v", got, want)
	}
}

func TestValidateCommandReadsStandardInputWithoutFile(t *testing.T) {
	t.Setenv(bootstrap.EnvNATSMaxPayload, "")

	original := runValidate
	t.Cleanup(func() { runValidate = original })

	var got validate.Args
	stubRunValidate(t, writeValidateConfig(t, validateWorkConfig), func(args validate.Args, runtime validate.Runtime) error {
		got = args
		runtime.Stdin = strings.NewReader(`{"order":123}`)
		return validate.Run(args, runtime)
	})

	var stdout, stderr bytes.Buffer
	code := Run([]string{"validate", "orders.created"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := validate.Args{Subject: "orders.created"}
	if got != want {
		t.Errorf("Args = %+v, want %+v", got, want)
	}
}

func TestValidateCommandFailuresExitOne(t *testing.T) {
	validPath := writeValidateFile(t, "order.json", `{"order":123}`)
	invalidPath := writeValidateFile(t, "invalid.json", `{"order":`)
	missingPath := filepath.Join(t.TempDir(), "missing.json")

	tests := []struct {
		name       string
		args       []string
		env        string
		config     string
		missingCfg bool
		want       []string
	}{
		{
			name:   "wildcard subject",
			args:   []string{"validate", "orders.*", validPath},
			config: validateWorkConfig,
			want:   []string{"orders.*", "literal"},
		},
		{
			name:   "unexpected subject",
			args:   []string{"validate", "orders.deleted", validPath},
			config: validateWorkConfig,
			want:   []string{"orders.deleted", "output"},
		},
		{
			name:   "invalid JSON",
			args:   []string{"validate", "orders.created", invalidPath},
			config: validateWorkConfig,
			want:   []string{invalidPath, "JSON"},
		},
		{
			name:   "oversized payload",
			args:   []string{"validate", "orders.created", validPath},
			env:    "10",
			config: validateWorkConfig,
			want:   []string{validPath, bootstrap.EnvNATSMaxPayload},
		},
		{
			name:   "unreadable file",
			args:   []string{"validate", "orders.created", missingPath},
			config: validateWorkConfig,
			want:   []string{missingPath, "read file"},
		},
		{
			name:       "missing work ConfigMap",
			args:       []string{"validate", "orders.created", validPath},
			missingCfg: true,
			want:       []string{"work ConfigMap"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(bootstrap.EnvNATSMaxPayload, tt.env)

			configPath := writeValidateConfig(t, tt.config)
			if tt.missingCfg {
				configPath = filepath.Join(t.TempDir(), "missing.yaml")
			}
			stubValidateConfig(t, configPath, nil)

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

func TestValidateCommandMissingSubjectExitOne(t *testing.T) {
	stubValidateConfig(t, writeValidateConfig(t, validateWorkConfig), nil)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"validate"}, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
}

func stubValidateConfig(t *testing.T, configPath string, stdin io.Reader) {
	t.Helper()

	stubRunValidate(t, configPath, func(args validate.Args, runtime validate.Runtime) error {
		if stdin != nil {
			runtime.Stdin = stdin
		}
		return validate.Run(args, runtime)
	})
}

func stubRunValidate(
	t *testing.T,
	configPath string,
	run func(validate.Args, validate.Runtime) error,
) {
	t.Helper()

	original := runValidate
	t.Cleanup(func() { runValidate = original })

	runValidate = func(args validate.Args, runtime validate.Runtime) error {
		runtime.ConfigPath = configPath
		return run(args, runtime)
	}
}

func writeValidateConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "work.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write work config: %v", err)
	}
	return path
}

func writeValidateFile(t *testing.T, name, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}
