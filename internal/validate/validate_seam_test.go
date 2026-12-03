//go:build seam

package validate

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestRunValidFile(t *testing.T) {
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"order":123}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunValidStandardInput(t *testing.T) {
	err := Run(Args{Subject: "orders.created", File: "-"}, Runtime{
		Getenv: emptyEnv,
		Stdin:  strings.NewReader(`{"order":123}`),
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
			err := Run(Args{Subject: tt.subject, File: "-"}, Runtime{
				Getenv: emptyEnv,
				Stdin:  strings.NewReader(`{"order":123}`),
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

func TestRunRejectsInvalidContent(t *testing.T) {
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
	files := fakeFilesystem{files: map[string][]byte{
		"order.json": []byte(`{"order":123}`),
	}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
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
	data := []byte(`{"order":"` + strings.Repeat("x", 4096) + `"}`)
	files := fakeFilesystem{files: map[string][]byte{"order.json": data}}

	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
		Getenv:     emptyEnv,
		Filesystem: files,
	})
	if err != nil {
		t.Fatalf("Run() error = %v, want no payload limit", err)
	}
}

func TestRunReportsUnreadableFile(t *testing.T) {
	err := Run(Args{Subject: "orders.created", File: "order.json"}, Runtime{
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
