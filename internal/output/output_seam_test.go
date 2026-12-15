//go:build seam

package output

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

const publishWorkConfig = `
command: [run]
out:
  - subject: orders.created
`

func TestRunWritesFileContent(t *testing.T) {
	configPath := writePublishConfig(t, publishWorkConfig)
	files := newFakeFilesystem()
	files.files["order.json"] = []byte(`{"order":123}`)

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	want := "/outputs/orders-created.json"
	if got := files.written(want); string(got) != `{"order":123}` {
		t.Errorf("output file %q = %q, want the file content", want, got)
	}
}

func TestRunWritesStandardInput(t *testing.T) {
	tests := []struct {
		name string
		file string
	}{
		{name: "dash", file: "-"},
		{name: "absent", file: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writePublishConfig(t, publishWorkConfig)
			files := newFakeFilesystem()

			err := Run(Args{Subject: "orders.created", File: tt.file}, Runtime{
				ConfigPath: configPath,
				Getenv:     emptyEnv,
				Filesystem: files,
				Stdin:      strings.NewReader(`{"order":123}`),
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if got := files.written("/outputs/orders-created.json"); string(got) != `{"order":123}` {
				t.Errorf("output file = %q, want the standard input", got)
			}
		})
	}
}

func TestRunUsesCustomOutputPath(t *testing.T) {
	configPath := writePublishConfig(t, `
command: [run]
out:
  - subject: review.created
    file: review.json
`)
	files := newFakeFilesystem()

	err := Run(Args{Subject: "review.created", File: "-"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
		Stdin:      strings.NewReader(`{"review":"created"}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got := files.written("review.json"); string(got) != `{"review":"created"}` {
		t.Errorf("output file = %q, want the standard input", got)
	}
}

func TestRunReplacesOutputFile(t *testing.T) {
	configPath := writePublishConfig(t, publishWorkConfig)
	files := newFakeFilesystem()
	files.files["/outputs/orders-created.json"] = []byte(`{"order":0}`)

	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got := files.written("/outputs/orders-created.json"); string(got) != `{"order":123}` {
		t.Errorf("output file = %q, want the replaced content", got)
	}
}

func TestRunCheckFailureWritesNothing(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		env     map[string]string
		config  string
		data    string
		want    []string
	}{
		{
			name:    "unexpected subject",
			subject: "orders.deleted",
			config:  publishWorkConfig,
			data:    `{"order":123}`,
			want:    []string{"orders.deleted", "output"},
		},
		{
			name:    "invalid JSON",
			subject: "orders.created",
			config:  publishWorkConfig,
			data:    `{"order":`,
			want:    []string{"JSON"},
		},
		{
			name:    "oversized payload",
			subject: "orders.created",
			env:     map[string]string{bootstrap.EnvNATSMaxPayload: "10"},
			config:  publishWorkConfig,
			data:    `{"order":123}`,
			want:    []string{bootstrap.EnvNATSMaxPayload},
		},
		{
			name:    "schema mismatch",
			subject: "orders.created",
			config: `
command: [run]
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
out:
  - subject: orders.created
    schema: order
`,
			data: `{"id":123}`,
			want: []string{"orders.created", "order", "/id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writePublishConfig(t, tt.config)
			files := newFakeFilesystem()

			err := Run(Args{Subject: tt.subject, File: "-"}, Runtime{
				ConfigPath: configPath,
				Getenv:     mapEnv(tt.env),
				Filesystem: files,
				Stdin:      strings.NewReader(tt.data),
			})
			if err == nil {
				t.Fatal("Run() error = nil, want a check failure")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if len(files.writes) != 0 {
				t.Errorf("wrote %v, want no output file", files.writes)
			}
		})
	}
}

func TestRunReportsMissingWorkConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")
	files := newFakeFilesystem()

	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		ConfigPath: path,
		Getenv:     emptyEnv,
		Filesystem: files,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a work ConfigMap failure")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error = %q, want it to name %q", err, path)
	}
	if len(files.writes) != 0 {
		t.Errorf("wrote %v, want no output file", files.writes)
	}
}

func TestOSFilesystemWriteFileCreatesParentDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviews", "review.json")

	if err := (OSFilesystem{}).WriteFile(path, []byte(`{"review":"created"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	if string(got) != `{"review":"created"}` {
		t.Errorf("output file = %q, want the file content", got)
	}
}

func TestRunReportsWriteFailure(t *testing.T) {
	configPath := writePublishConfig(t, publishWorkConfig)
	files := newFakeFilesystem()
	files.writeErr = errors.New("permission denied")

	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a write failure")
	}
	if !strings.Contains(err.Error(), "/outputs/orders-created.json") {
		t.Errorf("error = %q, want it to name the output file", err)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error = %q, want the write failure", err)
	}
}

func writePublishConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "work.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write work config: %v", err)
	}
	return path
}

type fakeFilesystem struct {
	files    map[string][]byte
	writes   map[string][]byte
	writeErr error
}

func newFakeFilesystem() *fakeFilesystem {
	return &fakeFilesystem{
		files:  make(map[string][]byte),
		writes: make(map[string][]byte),
	}
}

func (f *fakeFilesystem) ReadFile(name string) ([]byte, error) {
	data, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeFilesystem) WriteFile(name string, data []byte, _ fs.FileMode) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.files[name] = append([]byte(nil), data...)
	f.writes[name] = append([]byte(nil), data...)
	return nil
}

func (f *fakeFilesystem) written(name string) []byte {
	data, ok := f.writes[name]
	if !ok {
		return nil
	}
	return data
}

func emptyEnv(string) string {
	return ""
}

func mapEnv(values map[string]string) func(string) string {
	return func(name string) string {
		return values[name]
	}
}
