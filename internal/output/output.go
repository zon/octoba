// Package output checks an output and writes its file before a workflow
// publishes it.
package output

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/zon/octoba/internal/validate"
	"github.com/zon/octoba/internal/work"
)

// Args identify the subject and input an output checks.
type Args = validate.Args

// Filesystem reads an output input file and writes the output file.
type Filesystem interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
}

// OSFilesystem reads and writes files on the local filesystem.
type OSFilesystem struct{}

// ReadFile reads one local file.
func (OSFilesystem) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// WriteFile writes one local file.
func (OSFilesystem) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if dir := filepath.Dir(name); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(name, data, perm)
}

// Runtime holds the dependencies an output loads or replaces.
type Runtime struct {
	ConfigPath string
	Getenv     func(string) string
	Filesystem Filesystem
	Stdin      io.Reader
}

func (r Runtime) withDefaults() Runtime {
	if r.ConfigPath == "" {
		r.ConfigPath = work.ConfigPath
	}
	if r.Getenv == nil {
		r.Getenv = os.Getenv
	}
	if r.Filesystem == nil {
		r.Filesystem = OSFilesystem{}
	}
	if r.Stdin == nil {
		r.Stdin = os.Stdin
	}
	return r
}

// Run checks the subject and content, then writes the output file.
func Run(args Args, runtime Runtime) error {
	runtime = runtime.withDefaults()

	checked, err := validate.Check(args, validate.Runtime{
		ConfigPath: runtime.ConfigPath,
		Getenv:     runtime.Getenv,
		Filesystem: runtime.Filesystem,
		Stdin:      runtime.Stdin,
	})
	if err != nil {
		return err
	}

	path := checked.Output.FilePath()
	if err := runtime.Filesystem.WriteFile(path, checked.Data, 0o644); err != nil {
		return fmt.Errorf("write output file %q: %w", path, err)
	}
	return nil
}
