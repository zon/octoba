package config

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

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

		schema := c.Schemas[name]
		if schema == nil {
			return &Error{File: c.File, Field: field, Message: "schema must be an object or a file path"}
		}
		if !schema.fileForm {
			continue
		}

		file, err := resolveSchemaFile(schema.File, root)
		if err != nil {
			return &Error{File: c.File, Field: field, Message: err.Error()}
		}
		schema.File = file
	}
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
		return "", fmt.Errorf("resolve file path %q: %v", file, err)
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
