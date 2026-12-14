package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAcceptsInlineSchemaDocument(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	schema := set.Configs[0].Schemas["order"]
	if schema == nil {
		t.Fatal("schema order = nil, want the inline document")
	}
	if schema.File != "" {
		t.Errorf("schema file = %q, want no file path", schema.File)
	}
	if got := schema.Document["type"]; got != "object" {
		t.Errorf("schema type = %v, want object", got)
	}
	properties, ok := schema.Document["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties = %T, want an object", schema.Document["properties"])
	}
	if _, ok := properties["id"]; !ok {
		t.Errorf("schema properties = %v, want id", properties)
	}
}

func TestLoadAcceptsEmptyInlineSchemaAndPunctuatedName(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order.v1: {}
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	schema := set.Configs[0].Schemas["order.v1"]
	if schema == nil {
		t.Fatal("schema order.v1 = nil, want the inline document")
	}
	if schema.Document == nil {
		t.Fatal("schema document = nil, want an empty object")
	}
	if len(schema.Document) != 0 {
		t.Errorf("schema document = %v, want an empty object", schema.Document)
	}
}

func TestLoadAcceptsSchemaFileFromRepositoryRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  invoice: schemas/invoice.json
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	schema := set.Configs[0].Schemas["invoice"]
	if schema == nil {
		t.Fatal("schema invoice = nil, want the file path")
	}
	want := filepath.Join(root, "schemas", "invoice.json")
	if schema.File != want {
		t.Errorf("schema file = %q, want %q", schema.File, want)
	}
}

func TestLoadAllowsUnusedSchema(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  unused:
    type: string
triggers:
  orders.created:
    command: [run]
`)

	if _, err := Load(root); err != nil {
		t.Fatalf("Load() error = %v, want an unused schema to be allowed", err)
	}
}

func TestLoadRejectsInvalidSchemaName(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantField string
		contains  string
	}{
		{
			name:      "empty",
			schema:    `"": {type: object}`,
			wantField: "schemas.",
			contains:  "required",
		},
		{
			name:      "space",
			schema:    `"order id": {type: object}`,
			wantField: "schemas.order id",
			contains:  "whitespace",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschemas:\n  "+tt.schema+"\ntriggers:\n  orders.created:\n    command: [run]\n")

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error = %q, want it to contain %q", err, tt.contains)
			}
		})
	}
}

func TestLoadRejectsAbsoluteSchemaFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order: /schemas/order.json
triggers:
  orders.created:
    command: [run]
`)

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	if configErr.Field != "schemas.order" {
		t.Errorf("error field = %q, want %q", configErr.Field, "schemas.order")
	}
	if !strings.Contains(err.Error(), "relative") {
		t.Errorf("error = %q, want it to say the path must be relative", err)
	}
}

func TestLoadRejectsSchemaFileThatEscapesRepository(t *testing.T) {
	for _, file := range []string{"../order.json", "schemas/../../order.json"} {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschemas:\n  order: "+file+"\ntriggers:\n  orders.created:\n    command: [run]\n")

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.Field != "schemas.order" {
				t.Errorf("error field = %q, want %q", configErr.Field, "schemas.order")
			}
			if !strings.Contains(err.Error(), "escapes") {
				t.Errorf("error = %q, want it to say the path escapes the repository", err)
			}
		})
	}
}

func TestLoadRejectsEmptySchemaFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order: ""
triggers:
  orders.created:
    command: [run]
`)

	_, err := Load(root)
	configErr := requireConfigError(t, err)
	if configErr.Field != "schemas.order" {
		t.Errorf("error field = %q, want %q", configErr.Field, "schemas.order")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("error = %q, want it to say the path is empty", err)
	}
}

func TestLoadRejectsSchemaThatIsNeitherDocumentNorFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
schemas:
  order: [type, object]
triggers:
  orders.created:
    command: [run]
`)

	_, err := Load(root)
	if err == nil {
		t.Fatal("Load() error = nil, want a schema shape failure")
	}
	if !strings.Contains(err.Error(), "schema must be an object or a file path") {
		t.Errorf("error = %q, want it to name the accepted schema forms", err)
	}
}
