package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"unicode/utf8"

	"github.com/zon/octoba/internal/config"
)

// Output is one output value read after the command succeeds.
type Output struct {
	Subject string
	Data    []byte
}

func readOutput(filesystem Filesystem, output config.Output) ([]byte, bool, error) {
	path := output.FilePath()
	data, err := filesystem.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if output.Default == "" {
			return nil, false, fmt.Errorf(
				"read output %q: file %q does not exist and no default is set",
				output.Subject,
				path,
			)
		}
		data = []byte(output.Default)
	} else if err != nil {
		return nil, false, fmt.Errorf("read output %q from %q: %w", output.Subject, path, err)
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, nil
	}
	return data, true, nil
}

// SplitFanout returns each item of a fanout output body. The body must hold a
// JSON array.
func SplitFanout(data []byte) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("fanout output is not a JSON array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("fanout output is not a JSON array: %w", err)
	}
	return items, nil
}

func validateOutputJSON(output Output) error {
	if !utf8.Valid(output.Data) {
		return fmt.Errorf("validate output %q: not valid UTF-8", output.Subject)
	}
	if !json.Valid(output.Data) {
		return fmt.Errorf("validate output %q: not valid JSON", output.Subject)
	}
	return nil
}

func validateOutput(output Output, payloadLimit int64) error {
	if err := validateOutputJSON(output); err != nil {
		return err
	}
	if payloadLimit > 0 && int64(len(output.Data)) > payloadLimit {
		return fmt.Errorf(
			"validate output %q: %d bytes exceeds the NATS payload limit of %d bytes",
			output.Subject,
			len(output.Data),
			payloadLimit,
		)
	}
	return nil
}
