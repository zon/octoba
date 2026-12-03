package config

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// Output is one workflow output. A string is short form for an output subject.
type Output struct {
	Subject string `yaml:"subject"`
	Env     string `yaml:"env"`
	File    string `yaml:"file"`
	Default string `yaml:"default"`

	stringForm bool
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
