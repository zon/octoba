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

func validateOutput(output Output, payloadLimit int64) error {
	if !utf8.Valid(output.Data) {
		return fmt.Errorf("validate output %q: not valid UTF-8", output.Subject)
	}
	if !json.Valid(output.Data) {
		return fmt.Errorf("validate output %q: not valid JSON", output.Subject)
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
