package work

import (
	"bytes"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/zon/octoba/internal/schema"
)

// validateInputSchema checks a trigger source body against its named input
// schema. A schedule has no source body, so it skips the check.
func validateInputSchema(work Config, args Args, source Source) error {
	if work.Input == nil || work.Input.Schema == "" {
		return nil
	}

	name := work.Input.Schema
	subject := source.Subject
	if subject == "" {
		subject = args.Subject
	}
	context := fmt.Sprintf("validate trigger %q input schema %q for source subject %q", args.Name, name, subject)

	document, ok := work.Schemas[name]
	if !ok || document == nil {
		return fmt.Errorf("%s: schema document is missing from the work ConfigMap", context)
	}
	compiled, err := schema.Compile(name, document)
	if err != nil {
		return fmt.Errorf("%s: %w", context, err)
	}

	body, err := jsonschema.UnmarshalJSON(bytes.NewReader(source.Body))
	if err != nil {
		return inputFailure("%s: source body is not valid JSON: %v", context, err)
	}
	if err := compiled.Validate(body); err != nil {
		return inputFailure("%s: %v", context, err)
	}
	return nil
}
