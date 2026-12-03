package work

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"

	"github.com/zon/octoba/internal/config"
)

// Output is one output value read after the command succeeds.
type Output struct {
	Subject string
	Data    []byte
}

func readOutputs(filesystem Filesystem, outputs []config.Output) ([]Output, error) {
	read := make([]Output, 0, len(outputs))
	for _, output := range outputs {
		data, ok, err := readOutput(filesystem, output)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		read = append(read, Output{Subject: output.Subject, Data: data})
	}
	return read, nil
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
