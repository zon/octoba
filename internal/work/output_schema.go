package work

import (
	"bytes"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/schema"
)

// validateOutputSchema checks a named output body against its schema. Trigger
// and schedule outputs both use it.
func validateOutputSchema(work Config, args Args, output config.Output, data []byte) error {
	if output.Schema == "" {
		return nil
	}

	context := fmt.Sprintf(
		"validate workflow %q output subject %q schema %q",
		args.Name,
		output.Subject,
		output.Schema,
	)
	return ValidateOutputSchema(work, output, data, context)
}

// ValidateOutputSchema checks a configured output body against its named
// schema. The context starts every error message.
func ValidateOutputSchema(work Config, output config.Output, data []byte, context string) error {
	if output.Schema == "" {
		return nil
	}

	name := output.Schema
	document, ok := work.Schemas[name]
	if !ok || document == nil {
		return fmt.Errorf("%s: schema document is missing from the work ConfigMap", context)
	}
	compiled, err := schema.Compile(name, document)
	if err != nil {
		return fmt.Errorf("%s: %w", context, err)
	}

	body, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: output is not valid JSON: %v", context, err)
	}
	if err := compiled.Validate(body); err != nil {
		return fmt.Errorf("%s: %w", context, err)
	}
	return nil
}
