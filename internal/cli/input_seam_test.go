//go:build seam

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/input"
)

func TestInputCommandPrintsWorkflowInput(t *testing.T) {
	bodyPath := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(bodyPath, []byte(`{"order":123}`), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	var stdout, stderr bytes.Buffer
	stubInput(t, func(runtime input.Runtime) error {
		runtime.Path = bodyPath
		runtime.Stdout = &stdout
		return input.Run(runtime)
	})

	code := Run([]string{"input"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	if got := stdout.String(); got != `{"order":123}` {
		t.Errorf("stdout = %q, want the workflow input", got)
	}
}

func TestInputCommandPrintsNothingWithoutInput(t *testing.T) {
	bodyPath := filepath.Join(t.TempDir(), "missing.json")

	var stdout, stderr bytes.Buffer
	stubInput(t, func(runtime input.Runtime) error {
		runtime.Path = bodyPath
		runtime.Stdout = &stdout
		return input.Run(runtime)
	})

	code := Run([]string{"input"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
}

func TestInputCommandReadFailureExitsOne(t *testing.T) {
	bodyPath := filepath.Join(t.TempDir(), "body.json")
	if err := os.Mkdir(bodyPath, 0o755); err != nil {
		t.Fatalf("create unreadable input path: %v", err)
	}

	var stdout, stderr bytes.Buffer
	stubInput(t, func(runtime input.Runtime) error {
		runtime.Path = bodyPath
		runtime.Stdout = &stdout
		return input.Run(runtime)
	})

	code := Run([]string{"input"}, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), bodyPath) {
		t.Errorf("stderr does not name the input path:\n%s", stderr.String())
	}
}

func stubInput(t *testing.T, run func(input.Runtime) error) {
	t.Helper()

	original := runInput
	t.Cleanup(func() { runInput = original })
	runInput = run
}
