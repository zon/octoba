package config

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
)

// Output is one workflow output. A string is short form for an output subject.
type Output struct {
	Subject string `yaml:"subject" json:"subject"`
	Env     string `yaml:"env" json:"env,omitempty"`
	File    string `yaml:"file" json:"file,omitempty"`
	Default string `yaml:"default" json:"default,omitempty"`

	stringForm bool
}

// EnvironmentName returns the output environment variable name.
func (o Output) EnvironmentName() string {
	if o.Env != "" {
		return o.Env
	}
	if o.Subject == "" {
		return ""
	}
	return outputEnvironmentName(o.Subject)
}

// FilePath returns the output file path.
func (o Output) FilePath() string {
	if o.File != "" {
		return o.File
	}
	if o.Subject == "" {
		return ""
	}
	return outputFilePath(o.Subject)
}

// UnmarshalYAML accepts an output subject string or an output object.
func (o *Output) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var subject string
		if err := value.Decode(&subject); err != nil {
			return err
		}
		o.Subject = subject
		o.stringForm = true
		return nil
	case yaml.MappingNode:
		type output Output
		var parsed output
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*o = Output(parsed)
		return nil
	default:
		return fmt.Errorf("output must be a subject string or an object")
	}
}

func (c *Config) validateOutputs(pattern string, workflow *Workflow) error {
	field := func(index int, name string) string {
		value := fmt.Sprintf("workflows.%s.out[%d]", pattern, index)
		if name == "" {
			return value
		}
		return value + "." + name
	}

	envOwners := make(map[string]int, len(workflow.Out))
	fileOwners := make(map[string]int, len(workflow.Out))
	for index := range workflow.Out {
		output := &workflow.Out[index]
		subjectField := field(index, "subject")
		if output.stringForm {
			subjectField = field(index, "")
		}

		if output.Subject == "" {
			return &Error{File: c.File, Field: subjectField, Message: "required"}
		}

		if output.Env == "" {
			output.Env = outputEnvironmentName(output.Subject)
		}
		if output.File == "" {
			output.File = outputFilePath(output.Subject)
		}

		if previous, ok := envOwners[output.Env]; ok {
			return duplicateOutputError(
				c.File,
				field(index, "env"),
				"environment variable",
				output.Env,
				workflow.Out[previous].Subject,
				output.Subject,
			)
		}
		envOwners[output.Env] = index

		if previous, ok := fileOwners[output.File]; ok {
			return duplicateOutputError(
				c.File,
				field(index, "file"),
				"file path",
				output.File,
				workflow.Out[previous].Subject,
				output.Subject,
			)
		}
		fileOwners[output.File] = index

		for _, trigger := range workflow.Subjects {
			if subjects.Match(trigger, output.Subject) {
				return &Error{
					File:    c.File,
					Field:   subjectField,
					Message: fmt.Sprintf("output subject %q matches workflow trigger %q", output.Subject, trigger),
				}
			}
		}
	}

	return nil
}

func duplicateOutputError(file, field, kind, value, previousSubject, subject string) error {
	return &Error{
		File:  file,
		Field: field,
		Message: fmt.Sprintf(
			"outputs %q and %q both use %s %q",
			previousSubject,
			subject,
			kind,
			value,
		),
	}
}

func outputEnvironmentName(subject string) string {
	return "OUTPUT_" + strings.ToUpper(replaceNonAlphanumeric(subject, '_'))
}

func outputFilePath(subject string) string {
	return "/outputs/" + strings.ToLower(replaceNonAlphanumeric(subject, '-')) + ".json"
}

func replaceNonAlphanumeric(value string, replacement rune) string {
	var replaced strings.Builder
	replaced.Grow(len(value))

	for _, char := range value {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			replaced.WriteRune(char)
			continue
		}
		replaced.WriteRune(replacement)
	}

	return replaced.String()
}
