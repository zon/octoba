//go:build seam

package work

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestOSRunnerMapsChildExitCode(t *testing.T) {
	err := OSRunner{}.Run(context.Background(), Command{
		Name: "sh",
		Args: []string{"-c", "exit 7"},
		Env:  os.Environ(),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a command failure")
	}

	var failure *CommandFailure
	if !errors.As(err, &failure) {
		t.Fatalf("Run() error = %T, want a CommandFailure", err)
	}
	if failure.Code != 7 {
		t.Errorf("exit code = %d, want 7", failure.Code)
	}
	if !strings.Contains(err.Error(), "7") {
		t.Errorf("error = %q, want the exit code", err)
	}
}

func TestOSRunnerPassesOutputThrough(t *testing.T) {
	var stdout, stderr bytes.Buffer

	err := OSRunner{}.Run(context.Background(), Command{
		Name:   "sh",
		Args:   []string{"-c", "printf out; printf err >&2"},
		Env:    os.Environ(),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if stdout.String() != "out" {
		t.Errorf("stdout = %q, want out", stdout.String())
	}
	if stderr.String() != "err" {
		t.Errorf("stderr = %q, want err", stderr.String())
	}
}
