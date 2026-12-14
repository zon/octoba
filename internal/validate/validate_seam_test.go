//go:build seam

package validate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

const validateWorkConfig = `
command: [run]
out:
  - subject: orders.created
`

func TestRunValidFile(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"order":123}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunValidStandardInput(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)

	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunReadsStandardInputWithoutFile(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)

	err := Run(Args{Subject: "orders.created"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunRejectsNonLiteralSubject(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		want    string
	}{
		{name: "single wildcard", subject: "orders.*", want: "literal"},
		{name: "rest wildcard", subject: "orders.>", want: "literal"},
		{name: "empty token", subject: "orders..created", want: "empty token"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writeValidateConfig(t, validateWorkConfig)

			err := Run(Args{Subject: tt.subject, File: "-"}, Runtime{
				ConfigPath: configPath,
				Getenv:     emptyEnv,
				Stdin:      strings.NewReader(`{"order":123}`),
			})
			if err == nil {
				t.Fatal("Run() error = nil, want a subject failure")
			}
			if !strings.Contains(err.Error(), tt.subject) {
				t.Errorf("error = %q, want it to name %q", err, tt.subject)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestRunRejectsUnexpectedSubject(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)

	err := Run(Args{Subject: "orders.deleted", File: "-"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an output subject failure")
	}
	if !strings.Contains(err.Error(), "orders.deleted") {
		t.Errorf("error = %q, want it to name the subject", err)
	}
	if !strings.Contains(err.Error(), "output") {
		t.Errorf("error = %q, want it to name the output check", err)
	}
}

func TestRunRejectsMissingWorkConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")

	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		ConfigPath: path,
		Getenv:     emptyEnv,
		Stdin:      strings.NewReader(`{"order":123}`),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a work ConfigMap failure")
	}
	if !strings.Contains(err.Error(), "work ConfigMap") {
		t.Errorf("error = %q, want it to name the work ConfigMap", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error = %q, want it to name %q", err, path)
	}
}

func TestRunRejectsInvalidContent(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{name: "invalid JSON", data: []byte(`{"order":`), want: "JSON"},
		{name: "invalid UTF-8", data: []byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'}, want: "UTF-8"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := fakeFilesystem{files: map[string][]byte{"order.json": tt.data}}

			err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
				ConfigPath: configPath,
				Getenv:     emptyEnv,
				Filesystem: files,
			})
			if err == nil {
				t.Fatal("Run() error = nil, want a content failure")
			}
			if !strings.Contains(err.Error(), "order.json") {
				t.Errorf("error = %q, want it to name the file", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestRunRejectsOversizedPayload(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"order":123}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     mapEnv(map[string]string{bootstrap.EnvNATSMaxPayload: "10"}),
		Filesystem: files,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a payload failure")
	}
	if !strings.Contains(err.Error(), bootstrap.EnvNATSMaxPayload) {
		t.Errorf("error = %q, want it to name %q", err, bootstrap.EnvNATSMaxPayload)
	}
	if !strings.Contains(err.Error(), "10") {
		t.Errorf("error = %q, want it to name the limit", err)
	}
}

func TestRunWithoutPayloadLimit(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)
	data := []byte(`{"order":"` + strings.Repeat("x", 4096) + `"}`)
	files := fakeFilesystem{files: map[string][]byte{"order.json": data}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v, want no payload limit", err)
	}
}

func TestRunReportsUnreadableFile(t *testing.T) {
	configPath := writeValidateConfig(t, validateWorkConfig)

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: fakeFilesystem{err: errors.New("permission denied")},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a read failure")
	}
	if !strings.Contains(err.Error(), "order.json") {
		t.Errorf("error = %q, want it to name the file", err)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error = %q, want the read failure", err)
	}
}

func TestRunAcceptsSchemaMatch(t *testing.T) {
	configPath := writeValidateConfig(t, schemaWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"id":"123"}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunRejectsSchemaMismatch(t *testing.T) {
	configPath := writeValidateConfig(t, schemaWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"id":123}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a schema failure")
	}
	for _, want := range []string{"orders.created", "order", "/id"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}

func TestRunAcceptsFanoutArray(t *testing.T) {
	configPath := writeValidateConfig(t, fanoutWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"orders.json": []byte(`[{"id":"123"},{"id":"456"}]`),
	}}

	err := Run(Args{Subject: "orders.created", File: "orders.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunRejectsNonArrayFanoutOutput(t *testing.T) {
	configPath := writeValidateConfig(t, fanoutWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"orders.json": []byte(`{"id":"123"}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "orders.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a fanout array failure")
	}
	if !strings.Contains(err.Error(), "array") {
		t.Errorf("error = %q, want it to mention an array", err)
	}
}

func TestRunRejectsOversizedFanoutItem(t *testing.T) {
	configPath := writeValidateConfig(t, fanoutWorkConfig)
	files := fakeFilesystem{files: map[string][]byte{
		"orders.json": []byte(`[{"id":"123"},{"id":"45678901234567890"}]`),
	}}

	err := Run(Args{Subject: "orders.created", File: "orders.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     mapEnv(map[string]string{bootstrap.EnvNATSMaxPayload: "20"}),
		Filesystem: files,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a payload failure")
	}
	if !strings.Contains(err.Error(), bootstrap.EnvNATSMaxPayload) {
		t.Errorf("error = %q, want it to name %q", err, bootstrap.EnvNATSMaxPayload)
	}
}

func TestRunRejectsMissingSchemaDocument(t *testing.T) {
	configPath := writeValidateConfig(t, `
command: [run]
out:
  - subject: orders.created
    schema: absent
`)
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"id":"123"}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		ConfigPath: configPath,
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a missing schema failure")
	}
	for _, want := range []string{"orders.created", "absent", "missing"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}

const fanoutWorkConfig = `
command: [run]
schemas:
  order:
    type: array
    items:
      type: object
      required: [id]
      properties:
        id: {type: string}
out:
  - subject: orders.created
    schema: order
    fanout: true
`

const schemaWorkConfig = `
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
`

func writeValidateConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "work.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write work config: %v", err)
	}
	return path
}

type fakeFilesystem struct {
	files map[string][]byte
	err   error
}

func (f fakeFilesystem) ReadFile(name string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	data, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), data...), nil
}

func emptyEnv(string) string {
	return ""
}

func mapEnv(values map[string]string) func(string) string {
	return func(name string) string {
		return values[name]
	}
}
