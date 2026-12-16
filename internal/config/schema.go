package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/zon/octoba/internal/schema"
	"go.yaml.in/yaml/v4"
)

// Schema is one named JSON Schema document, inline or from a file path.
type Schema struct {
	Document map[string]any `yaml:"-" json:"-"`
	File     string         `yaml:"-" json:"-"`

	fileForm bool
}

// UnmarshalYAML accepts an inline JSON Schema object or a file path string.
func (s *Schema) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var file string
		if err := value.Decode(&file); err != nil {
			return err
		}
		s.File = file
		s.fileForm = true
		return nil
	case yaml.MappingNode:
		var document map[string]any
		if err := value.Decode(&document); err != nil {
			return err
		}
		s.Document = document
		return nil
	default:
		return fmt.Errorf("schema must be an object or a file path")
	}
}

func (c *Config) resolveSchemas(root string) error {
	for _, name := range schemaNames(c.Schemas) {
		field := "schemas." + name
		if err := validateSchemaName(name); err != nil {
			return &Error{File: c.File, Field: field, Message: err.Error()}
		}

		entry := c.Schemas[name]
		if entry == nil {
			return &Error{File: c.File, Field: field, Message: "schema must be an object or a file path"}
		}
		if entry.fileForm {
			file, err := resolveSchemaFile(entry.File, root)
			if err != nil {
				return &Error{File: c.File, Field: field, Message: err.Error()}
			}
			entry.File = file
			if err := entry.loadDocument(); err != nil {
				return &Error{File: c.File, Field: field, Message: err.Error()}
			}
		}
		if _, err := schema.Compile(name, entry.Document); err != nil {
			message := err.Error()
			if entry.File != "" {
				message = fmt.Sprintf("file %q: %s", entry.File, message)
			}
			return &Error{File: c.File, Field: field, Message: message}
		}
	}
	return nil
}

func (c *Config) validateInputSchema(prefix string, workflow *Workflow) error {
	if workflow.Input == nil {
		return nil
	}
	return c.validateSchemaReference(prefix+".input.schema", workflow.Input.Schema)
}

func (c *Config) validateSchemaReference(field, name string) error {
	if name == "" {
		return nil
	}
	if _, ok := c.Schemas[name]; ok {
		return nil
	}
	return &Error{
		File:    c.File,
		Field:   field,
		Message: fmt.Sprintf("schema %q is not defined in schemas", name),
	}
}

// ValidateFanoutSchema checks that a schema document can hold the array a
// fanout output requires.
func ValidateFanoutSchema(name string, document map[string]any) error {
	value, ok := document["type"]
	if !ok {
		return nil
	}
	types := schemaTypeNames(value)
	if len(types) == 0 {
		return nil
	}
	for _, value := range types {
		if value == "array" {
			return nil
		}
	}
	return fmt.Errorf("schema %q type %s conflicts with fanout: output must be an array", name, strings.Join(types, ", "))
}

func schemaTypeNames(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	case []any:
		names := make([]string, 0, len(typed))
		for _, item := range typed {
			name, ok := item.(string)
			if !ok {
				return nil
			}
			names = append(names, name)
		}
		return names
	default:
		return nil
	}
}

func (s *Schema) loadDocument() error {
	data, err := os.ReadFile(s.File)
	if err != nil {
		return fmt.Errorf("read file %q: %v", s.File, err)
	}

	var document any
	if err := yaml.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("parse file %q: %v", s.File, err)
	}
	object, ok := document.(map[string]any)
	if !ok {
		return fmt.Errorf("file %q must hold a JSON object", s.File)
	}
	s.Document = object
	return nil
}

func validateSchemaName(name string) error {
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if strings.ContainsFunc(name, unicode.IsSpace) {
		return fmt.Errorf("name %q must not contain whitespace", name)
	}
	return nil
}

func resolveSchemaFile(file, root string) (string, error) {
	if file == "" {
		return "", fmt.Errorf("file path is empty")
	}
	if filepath.IsAbs(file) {
		return "", fmt.Errorf("file path %q must be relative to the repository root", file)
	}

	clean := filepath.Clean(file)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file path %q escapes the repository", file)
	}

	resolved, err := filepath.Abs(filepath.Join(root, clean))
	if err != nil {
		return "", fmt.Errorf("resolve file path %q: %w", file, err)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	realPath, err := filepath.EvalSymlinks(resolved)
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve file path %q: %w", file, err)
	}
	if err == nil {
		rel, err := filepath.Rel(realRoot, realPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("file path %q escapes the repository", file)
		}
	}
	return resolved, nil
}

func schemaNames(schemas map[string]*Schema) []string {
	names := make([]string, 0, len(schemas))
	for name := range schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
