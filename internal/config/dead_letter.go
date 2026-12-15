package config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v4"
)

// DeadLetter configures where a workflow publishes a message it cannot process.
type DeadLetter struct {
	Subject  string `yaml:"subject" json:"subject"`
	Attempts int    `yaml:"attempts" json:"attempts"`
}

// UnmarshalJSON applies the same defaults as UnmarshalYAML.
func (d *DeadLetter) UnmarshalJSON(data []byte) error {
	type deadLetter DeadLetter
	parsed := deadLetter{Attempts: 1}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*d = DeadLetter(parsed)
	return nil
}

// UnmarshalYAML accepts a dead-letter subject string or a dead-letter object.
func (d *DeadLetter) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var subject string
		if err := value.Decode(&subject); err != nil {
			return err
		}
		d.Subject = subject
		d.Attempts = 1
		return nil
	case yaml.MappingNode:
		type deadLetter DeadLetter
		parsed := deadLetter{Attempts: 1}
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*d = DeadLetter(parsed)
		return nil
	default:
		return fmt.Errorf("deadLetter must be a subject string or an object")
	}
}

// UnmarshalYAML records whether a workflow sets deadLetter, so an explicit null
// can disable the top-level default while an omitted value inherits it. It also
// records whether the workflow sets prompt, subjects, or input, so an empty
// prompt is rejected and a schedule cannot set subjects or input.
func (w *Workflow) UnmarshalYAML(value *yaml.Node) error {
	mutexNode, decodeNode := takeMappingValue(value, "mutex")
	type workflow Workflow
	var parsed workflow
	if err := decodeNode.Decode(&parsed); err != nil {
		return err
	}
	*w = Workflow(parsed)
	mutex, mutexFromName, err := parseWorkflowMutex(mutexNode)
	if err != nil {
		return err
	}
	w.Mutex = mutex
	w.mutexFromName = mutexFromName
	w.deadLetterSet = hasMappingKey(value, "deadLetter")
	w.promptSet = hasMappingKey(value, "prompt")
	w.subjectsSet = hasMappingKey(value, "subjects")
	w.inputSet = hasMappingKey(value, "input")
	return nil
}

func hasMappingKey(value *yaml.Node, key string) bool {
	if value.Kind != yaml.MappingNode {
		return false
	}
	for index := 0; index+1 < len(value.Content); index += 2 {
		if value.Content[index].Value == key {
			return true
		}
	}
	return false
}

func takeMappingValue(value *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if value.Kind != yaml.MappingNode {
		return nil, value
	}
	var taken *yaml.Node
	content := make([]*yaml.Node, 0, len(value.Content))
	for index := 0; index+1 < len(value.Content); index += 2 {
		if value.Content[index].Value == key {
			taken = value.Content[index+1]
			continue
		}
		content = append(content, value.Content[index], value.Content[index+1])
	}
	if taken == nil {
		return nil, value
	}
	copied := *value
	copied.Content = content
	return taken, &copied
}

func (c *Config) validateTopLevelDeadLetter() error {
	if c.DeadLetter == nil {
		return nil
	}
	return validateDeadLetter(c.DeadLetter, c.File, "deadLetter")
}

func (c *Config) validateWorkflowDeadLetter(prefix string, workflow *Workflow) error {
	if !workflow.deadLetterSet && workflow.DeadLetter == nil {
		workflow.DeadLetter = c.DeadLetter
	}
	if workflow.DeadLetter == nil {
		return nil
	}

	field := prefix + ".deadLetter"
	if err := validateDeadLetter(workflow.DeadLetter, c.File, field); err != nil {
		return err
	}

	for _, trigger := range workflow.Subjects {
		if !subjects.Match(trigger, workflow.DeadLetter.Subject) {
			continue
		}
		return &Error{
			File:  c.File,
			Field: field + ".subject",
			Message: fmt.Sprintf(
				"dead-letter subject %q matches workflow trigger %q",
				workflow.DeadLetter.Subject,
				trigger,
			),
		}
	}
	return nil
}

func validateDeadLetter(deadLetter *DeadLetter, file, field string) error {
	if deadLetter.Subject == "" {
		return &Error{File: file, Field: field + ".subject", Message: "required"}
	}
	if strings.ContainsAny(deadLetter.Subject, "*>") {
		return &Error{
			File:    file,
			Field:   field + ".subject",
			Message: fmt.Sprintf("dead-letter subject %q must be literal", deadLetter.Subject),
		}
	}
	if err := subjects.ValidatePattern(deadLetter.Subject); err != nil {
		return &Error{File: file, Field: field + ".subject", Message: err.Error()}
	}
	if deadLetter.Attempts < 1 {
		return &Error{
			File:    file,
			Field:   field + ".attempts",
			Message: fmt.Sprintf("attempts must be 1 or more, got %d", deadLetter.Attempts),
		}
	}
	return nil
}
