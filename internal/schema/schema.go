// Package schema compiles JSON Schema documents.
package schema

import (
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const documentURL = "octoba://schema/document"

// Schema is a compiled JSON Schema document.
type Schema struct {
	compiled *jsonschema.Schema
}

// Compile compiles a JSON Schema draft 2020-12 document held as a JSON object.
// A reference resolves only inside the document.
func Compile(name string, document any) (*Schema, error) {
	object, ok := document.(map[string]any)
	if !ok || object == nil {
		return nil, &Error{Name: name, Message: "document must be a JSON object"}
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(insideDocumentLoader{})

	if err := compiler.AddResource(documentURL, object); err != nil {
		return nil, &Error{Name: name, Message: err.Error(), Cause: err}
	}
	compiled, err := compiler.Compile(documentURL)
	if err != nil {
		return nil, &Error{Name: name, Message: err.Error(), Cause: err}
	}

	return &Schema{compiled: compiled}, nil
}

// Validate reports whether value matches the compiled schema.
func (s *Schema) Validate(value any) error {
	if s == nil || s.compiled == nil {
		return fmt.Errorf("schema is not compiled")
	}
	return s.compiled.Validate(value)
}

// Error reports the schema and the failing value or path.
type Error struct {
	Name    string
	Message string
	Cause   error
}

func (e *Error) Error() string {
	return fmt.Sprintf("schema %q: %s", e.Name, e.Message)
}

func (e *Error) Unwrap() error {
	return e.Cause
}

type insideDocumentLoader struct{}

func (insideDocumentLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("$ref %q does not resolve inside the schema document", url)
}
