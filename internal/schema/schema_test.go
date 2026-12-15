package schema

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCompileValidDocument(t *testing.T) {
	document := map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type":    "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	}

	compiled, err := Compile("order", document)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if compiled == nil {
		t.Fatal("Compile() = nil, want a compiled schema")
	}
}

func TestCompileEmptyObject(t *testing.T) {
	if _, err := Compile("anything", map[string]any{}); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}

func TestCompileReusesCompiledDocument(t *testing.T) {
	document := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	}

	first, err := Compile("reused", document)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	second, err := Compile("reused", map[string]any{
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
		"type": "object",
	})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if first != second {
		t.Fatal("Compile() returned a new schema for the same document")
	}
}

func TestCompileRecompilesChangedDocument(t *testing.T) {
	document := map[string]any{"type": "object"}

	first, err := Compile("changed", document)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	document["type"] = "string"
	second, err := Compile("changed", document)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if first == second {
		t.Fatal("Compile() reused a schema after the document changed")
	}
	if err := second.Validate("text"); err != nil {
		t.Fatalf("Validate() error = %v, want a string to match", err)
	}
	if err := second.Validate(map[string]any{}); err == nil {
		t.Fatal("Validate() error = nil, want an object to fail")
	}
}

func TestCompileConcurrentReuse(t *testing.T) {
	document := map[string]any{"type": "object"}
	const calls = 8

	schemas := make([]*Schema, calls)
	errs := make([]error, calls)
	var wait sync.WaitGroup
	wait.Add(calls)
	for index := range calls {
		go func() {
			defer wait.Done()
			schemas[index], errs[index] = Compile("concurrent", document)
		}()
	}
	wait.Wait()

	for index := range calls {
		if errs[index] != nil {
			t.Fatalf("Compile() error = %v", errs[index])
		}
		if schemas[index] != schemas[0] {
			t.Fatalf("Compile() returned a different schema for call %d", index)
		}
	}
}

func TestCompileResolvesLocalReference(t *testing.T) {
	document := map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"$defs": map[string]any{
			"identifier": map[string]any{"type": "string"},
		},
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"$ref": "#/$defs/identifier"},
		},
	}

	if _, err := Compile("order", document); err != nil {
		t.Fatalf("Compile() error = %v, want the local reference to resolve", err)
	}
}

func TestCompileRejectsReferenceOutsideDocument(t *testing.T) {
	tests := []struct {
		name string
		ref  string
	}{
		{name: "remote schema", ref: "https://example.com/order.json"},
		{name: "relative file", ref: "schemas/order.json"},
		{name: "absolute file", ref: "/schemas/order.json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			document := map[string]any{"$ref": tt.ref}

			_, err := Compile("order", document)
			if err == nil {
				t.Fatal("Compile() error = nil, want a reference failure")
			}
			if !strings.Contains(err.Error(), "order") {
				t.Errorf("error = %q, want it to name the schema", err)
			}
			if !strings.Contains(err.Error(), tt.ref) {
				t.Errorf("error = %q, want it to name %q", err, tt.ref)
			}
		})
	}
}

func TestCompileRejectsMissingLocalReference(t *testing.T) {
	document := map[string]any{"$ref": "#/$defs/missing"}

	_, err := Compile("order", document)
	if err == nil {
		t.Fatal("Compile() error = nil, want a reference failure")
	}
	if !strings.Contains(err.Error(), "order") {
		t.Errorf("error = %q, want it to name the schema", err)
	}
	if !strings.Contains(err.Error(), "#/$defs/missing") {
		t.Errorf("error = %q, want it to name the failing path", err)
	}
}

func TestCompileRejectsDocumentThatDoesNotCompile(t *testing.T) {
	tests := []struct {
		name     string
		document map[string]any
		path     string
	}{
		{
			name:     "invalid type",
			document: map[string]any{"type": "banana"},
			path:     "/type",
		},
		{
			name:     "invalid pattern",
			document: map[string]any{"pattern": "["},
			path:     "/pattern",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile("order", tt.document)
			if err == nil {
				t.Fatal("Compile() error = nil, want a compile failure")
			}
			if !strings.Contains(err.Error(), "order") {
				t.Errorf("error = %q, want it to name the schema", err)
			}
			if !strings.Contains(err.Error(), tt.path) {
				t.Errorf("error = %q, want it to name the failing path %q", err, tt.path)
			}
		})
	}
}

func TestCompileErrorKeepsCause(t *testing.T) {
	tests := []struct {
		name     string
		document map[string]any
		target   any
	}{
		{
			name:     "invalid schema",
			document: map[string]any{"type": "banana"},
			target:   new(*jsonschema.SchemaValidationError),
		},
		{
			name:     "unresolved reference",
			document: map[string]any{"$ref": "https://example.com/order.json"},
			target:   new(*jsonschema.LoadURLError),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile("order", tt.document)
			if err == nil {
				t.Fatal("Compile() error = nil, want a compile failure")
			}
			if !errors.As(err, tt.target) {
				t.Errorf("Compile() error = %v, want cause %T", err, tt.target)
			}
		})
	}
}

func TestValidateMatchingValue(t *testing.T) {
	compiled, err := Compile("order", map[string]any{
		"type":     "object",
		"required": []any{"id"},
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	if err := compiled.Validate(map[string]any{"id": "123"}); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateReportsFailingPath(t *testing.T) {
	compiled, err := Compile("order", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	err = compiled.Validate(map[string]any{"id": 123})
	if err == nil {
		t.Fatal("Validate() error = nil, want a mismatch")
	}
	if !strings.Contains(err.Error(), "/id") {
		t.Errorf("error = %q, want it to name the failing path", err)
	}
}

func TestCompileDefaultsToDraft2020(t *testing.T) {
	document := map[string]any{"prefixItems": "not an array"}

	_, err := Compile("order", document)
	if err == nil {
		t.Fatal("Compile() error = nil, want a draft 2020-12 compile failure")
	}
	if !strings.Contains(err.Error(), "/prefixItems") {
		t.Errorf("error = %q, want it to name the failing path", err)
	}
}

func TestCompileRejectsDocumentThatIsNotAnObject(t *testing.T) {
	tests := []struct {
		name     string
		document any
	}{
		{name: "string", document: "not a schema"},
		{name: "array", document: []any{"not", "a", "schema"}},
		{name: "boolean", document: true},
		{name: "null", document: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile("order", tt.document)
			if err == nil {
				t.Fatal("Compile() error = nil, want a document failure")
			}
			if !strings.Contains(err.Error(), "order") {
				t.Errorf("error = %q, want it to name the schema", err)
			}
			if !strings.Contains(err.Error(), "object") {
				t.Errorf("error = %q, want it to say the document is not an object", err)
			}
		})
	}
}
