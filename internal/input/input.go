// Package input prints the workflow input a work step wrote before it runs.
package input

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// BodyPath is where a work step writes the workflow input.
const BodyPath = "/inputs/body.json"

// Filesystem reads the workflow input file.
type Filesystem interface {
	ReadFile(name string) ([]byte, error)
}

// OSFilesystem reads files on the local filesystem.
type OSFilesystem struct{}

// ReadFile reads one local file.
func (OSFilesystem) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// Runtime holds the dependencies an input command loads or replaces.
type Runtime struct {
	Path       string
	Filesystem Filesystem
	Stdout     io.Writer
}

func (r Runtime) withDefaults() Runtime {
	if r.Path == "" {
		r.Path = BodyPath
	}
	if r.Filesystem == nil {
		r.Filesystem = OSFilesystem{}
	}
	if r.Stdout == nil {
		r.Stdout = os.Stdout
	}
	return r
}

// Run writes the workflow input to standard output when it exists.
func Run(runtime Runtime) error {
	runtime = runtime.withDefaults()

	data, err := runtime.Filesystem.ReadFile(runtime.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read workflow input %q: %w", runtime.Path, err)
	}
	if _, err := runtime.Stdout.Write(data); err != nil {
		return fmt.Errorf("write workflow input to stdout: %w", err)
	}
	return nil
}
