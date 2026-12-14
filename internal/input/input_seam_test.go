//go:build seam

package input

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func TestRunPrintsWorkflowInput(t *testing.T) {
	files := fakeFilesystem{files: map[string][]byte{
		BodyPath: []byte(`{"order":123}`),
	}}
	var stdout bytes.Buffer

	err := Run(Runtime{
		Filesystem: files,
		Stdout:     &stdout,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := stdout.String(); got != `{"order":123}` {
		t.Errorf("stdout = %q, want the workflow input", got)
	}
}

func TestRunPrintsNothingWhenInputIsAbsent(t *testing.T) {
	var stdout bytes.Buffer

	err := Run(Runtime{
		Filesystem: fakeFilesystem{files: map[string][]byte{}},
		Stdout:     &stdout,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
}

func TestRunUsesCustomPath(t *testing.T) {
	files := fakeFilesystem{files: map[string][]byte{
		"/tmp/body.json": []byte(`{"id":1}`),
	}}
	var stdout bytes.Buffer

	err := Run(Runtime{
		Path:       "/tmp/body.json",
		Filesystem: files,
		Stdout:     &stdout,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := stdout.String(); got != `{"id":1}` {
		t.Errorf("stdout = %q, want the custom input", got)
	}
}

func TestRunReportsReadFailure(t *testing.T) {
	err := Run(Runtime{
		Filesystem: fakeFilesystem{readErr: errors.New("permission denied")},
		Stdout:     &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a read failure")
	}
	if !strings.Contains(err.Error(), BodyPath) {
		t.Errorf("error = %q, want it to name %q", err, BodyPath)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error = %q, want the read failure", err)
	}
}

func TestRunReportsWriteFailure(t *testing.T) {
	err := Run(Runtime{
		Filesystem: fakeFilesystem{files: map[string][]byte{
			BodyPath: []byte(`{"order":123}`),
		}},
		Stdout: failingWriter{},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a write failure")
	}
	if !strings.Contains(err.Error(), "stdout") {
		t.Errorf("error = %q, want it to name standard output", err)
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("error = %q, want the write failure", err)
	}
}

type fakeFilesystem struct {
	files   map[string][]byte
	readErr error
}

func (f fakeFilesystem) ReadFile(name string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	data, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), data...), nil
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}
