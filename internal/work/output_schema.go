package work

import (
	"encoding/json"
	"fmt"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/schema"
)

// validateOutputSchema checks a named output body against its schema. Trigger
// and schedule outputs both use it.
func validateOutputSchema(work Config, args Args, output config.Output, data []byte) error {
	if output.Schema == "" {
		return nil
	}

	name := output.Schema
	context := fmt.Sprintf("validate workflow %q output subject %q schema %q", args.Name, output.Subject, name)

	document, ok := work.Schemas[name]
	if !ok || document == nil {
		return fmt.Errorf("%s: schema document is missing from the work ConfigMap", context)
	}
	compiled, err := schema.Compile(name, document)
	if err != nil {
		return fmt.Errorf("%s: %w", context, err)
	}

	var body any
	if err := json.Unmarshal(data, &body); err != nil {
		return fmt.Errorf("%s: output is not valid JSON: %v", context, err)
	}
	if err := compiled.Validate(body); err != nil {
		return fmt.Errorf("%s: %w", context, err)
	}
	return nil
}
