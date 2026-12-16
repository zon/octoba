//go:build seam

package work

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestOSRunnerBoundsWaitForInheritedPipes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdout := &cancelWriter{cancel: cancel}

	done := make(chan error, 1)
	go func() {
		done <- OSRunner{}.Run(ctx, Command{
			Name:   "sh",
			Args:   []string{"-c", "sleep 30 & echo $!; wait"},
			Env:    os.Environ(),
			Stdout: stdout,
		})
	}()
	defer stdout.killChild()

	select {
	case err := <-done:
		var failure *CommandFailure
		if !errors.As(err, &failure) {
			t.Fatalf("Run() error = %T, want a CommandFailure", err)
		}
		if failure.Code != 137 {
			t.Errorf("exit code = %d, want 137", failure.Code)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Run() did not return after the context was canceled")
	}
}

type cancelWriter struct {
	mu     sync.Mutex
	pid    string
	cancel context.CancelFunc
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.pid += string(p)
	w.mu.Unlock()
	w.cancel()
	return len(p), nil
}

func (w *cancelWriter) killChild() {
	w.mu.Lock()
	pid := strings.TrimSpace(w.pid)
	w.mu.Unlock()
	if pid == "" {
		return
	}
	child, err := strconv.Atoi(pid)
	if err != nil {
		return
	}
	process, err := os.FindProcess(child)
	if err != nil {
		return
	}
	_ = process.Kill()
}
