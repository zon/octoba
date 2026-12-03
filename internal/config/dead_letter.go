package config

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// DeadLetter configures where a workflow publishes a message it cannot process.
type DeadLetter struct {
	Subject  string `yaml:"subject"`
	Attempts int    `yaml:"attempts"`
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
		return nil
	case yaml.MappingNode:
		type deadLetter DeadLetter
		var parsed deadLetter
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*d = DeadLetter(parsed)
		return nil
	default:
		return fmt.Errorf("deadLetter must be a subject string or an object")
	}
}
