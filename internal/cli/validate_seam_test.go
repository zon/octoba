//go:build seam

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/validate"
)

func TestValidateCommandValidFile(t *testing.T) {
	path := writeValidateFile(t, "order.json", `{"order":123}`)
	t.Setenv(bootstrap.EnvNATSMaxPayload, "")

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
	runValidate = func(args validate.Args, runtime validate.Runtime) error {
		got = args
		runtime.Stdin = strings.NewReader(`{"order":123}`)
		return validate.Run(args, runtime)
	}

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

func TestValidateCommandFailuresExitOne(t *testing.T) {
	validPath := writeValidateFile(t, "order.json", `{"order":123}`)
	invalidPath := writeValidateFile(t, "invalid.json", `{"order":`)
	missingPath := filepath.Join(t.TempDir(), "missing.json")

	tests := []struct {
		name string
		args []string
		env  string
		want []string
	}{
		{
			name: "wildcard subject",
			args: []string{"validate", "orders.*", validPath},
			want: []string{"orders.*", "literal"},
		},
		{
			name: "invalid JSON",
			args: []string{"validate", "orders.created", invalidPath},
			want: []string{invalidPath, "JSON"},
		},
		{
			name: "oversized payload",
			args: []string{"validate", "orders.created", validPath},
			env:  "10",
			want: []string{validPath, bootstrap.EnvNATSMaxPayload},
		},
		{
			name: "unreadable file",
			args: []string{"validate", "orders.created", missingPath},
			want: []string{missingPath, "read file"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(bootstrap.EnvNATSMaxPayload, tt.env)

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

func TestValidateCommandMissingArgumentsExitOne(t *testing.T) {
	tests := [][]string{
		{"validate"},
		{"validate", "orders.created"},
	}

	for _, args := range tests {
		var stdout, stderr bytes.Buffer
		code := Run(args, &stdout, &stderr)

		if code != 1 {
			t.Errorf("Run(%v) = %d, want 1; stderr: %s", args, code, stderr.String())
		}
	}
}

func writeValidateFile(t *testing.T, name, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}
