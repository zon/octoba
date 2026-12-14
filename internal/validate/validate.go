// Package validate checks an output subject and payload before publishing.
package validate

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/subjects"
	"github.com/zon/octoba/internal/work"
	"k8s.io/apimachinery/pkg/api/resource"
)

const standardInput = "standard input"

// Args identify the subject and input a validation checks.
type Args struct {
	Subject string
	File    string
}

// Checked is a named output and the content that passed its checks.
type Checked struct {
	Output config.Output
	Data   []byte
}

// Filesystem reads a validation input file.
type Filesystem interface {
	ReadFile(name string) ([]byte, error)
}

// OSFilesystem reads files on the local filesystem.
type OSFilesystem struct{}

// ReadFile reads one local file.
func (OSFilesystem) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// Runtime holds the dependencies a validation loads or replaces.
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

// Run validates the subject and the file or standard input content.
func Run(args Args, runtime Runtime) error {
	_, err := Check(args, runtime)
	return err
}

// Check validates the subject and content, then returns the named output.
func Check(args Args, runtime Runtime) (Checked, error) {
	runtime = runtime.withDefaults()

	if err := ValidateSubject(args.Subject); err != nil {
		return Checked{}, err
	}

	workConfig, err := work.LoadConfig(runtime.ConfigPath)
	if err != nil {
		return Checked{}, err
	}
	output, ok := workConfig.FindOutput(args.Subject)
	if !ok {
		return Checked{}, fmt.Errorf("subject %q: not an output in the work ConfigMap", args.Subject)
	}

	data, source, err := readInput(args, runtime)
	if err != nil {
		return Checked{}, err
	}

	limit, err := payloadLimit(runtime.Getenv)
	if err != nil {
		return Checked{}, err
	}
	if output.Fanout {
		if err := validateFanoutPayload(output, source, data, limit); err != nil {
			return Checked{}, err
		}
	} else if err := ValidatePayload(source, data, limit); err != nil {
		return Checked{}, err
	}

	context := fmt.Sprintf("output subject %q schema %q", output.Subject, output.Schema)
	if err := work.ValidateOutputSchema(workConfig, output, data, context); err != nil {
		return Checked{}, err
	}
	return Checked{Output: output, Data: data}, nil
}

func validateFanoutPayload(output config.Output, source string, data []byte, limit int64) error {
	if err := ValidatePayload(source, data, 0); err != nil {
		return err
	}
	items, err := work.SplitFanout(data)
	if err != nil {
		return fmt.Errorf("%s: output subject %q: %w", source, output.Subject, err)
	}
	for index, item := range items {
		itemSource := fmt.Sprintf("%s item %d", source, index)
		if err := ValidatePayload(itemSource, item, limit); err != nil {
			return err
		}
	}
	return nil
}

// ValidateSubject reports whether subject is a literal NATS subject.
func ValidateSubject(subject string) error {
	if strings.ContainsAny(subject, "*>") {
		return fmt.Errorf("subject %q: must be literal", subject)
	}
	if err := subjects.ValidatePattern(subject); err != nil {
		return fmt.Errorf("subject %q: %w", subject, err)
	}
	return nil
}

// ValidatePayload reports whether data is UTF-8 JSON within limit. A limit of
// zero or less means there is no payload limit.
func ValidatePayload(source string, data []byte, limit int64) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("%s: not valid UTF-8", source)
	}
	if !json.Valid(data) {
		return fmt.Errorf("%s: not valid JSON", source)
	}
	if limit > 0 && int64(len(data)) > limit {
		return fmt.Errorf(
			"%s: %d bytes exceeds the NATS_MAX_PAYLOAD limit of %d bytes",
			source,
			len(data),
			limit,
		)
	}
	return nil
}

func readInput(args Args, runtime Runtime) ([]byte, string, error) {
	if args.File == "" || args.File == "-" {
		data, err := io.ReadAll(runtime.Stdin)
		if err != nil {
			return nil, standardInput, fmt.Errorf("read %s: %w", standardInput, err)
		}
		return data, standardInput, nil
	}

	data, err := runtime.Filesystem.ReadFile(args.File)
	if err != nil {
		return nil, args.File, fmt.Errorf("read file %q: %w", args.File, err)
	}
	return data, fmt.Sprintf("file %q", args.File), nil
}

func payloadLimit(getenv func(string) string) (int64, error) {
	value := strings.TrimSpace(getenv(bootstrap.EnvNATSMaxPayload))
	if value == "" {
		return 0, nil
	}

	limit, err := resource.ParseQuantity(value)
	if err != nil || limit.Sign() <= 0 {
		return 0, fmt.Errorf("%s: invalid quantity %q", bootstrap.EnvNATSMaxPayload, value)
	}
	return limit.Value(), nil
}
