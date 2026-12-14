package config

import (
	"fmt"

	"go.yaml.in/yaml/v4"
	"k8s.io/apimachinery/pkg/util/validation"
)

func parseWorkflowMutex(node *yaml.Node) (*string, bool, error) {
	if node == nil || node.Tag == "!!null" {
		return nil, false, nil
	}
	if node.Kind != yaml.ScalarNode {
		return nil, false, fmt.Errorf("mutex must be a DNS label or a boolean")
	}
	if node.Tag == "!!bool" {
		var enabled bool
		if err := node.Decode(&enabled); err != nil {
			return nil, false, err
		}
		if !enabled {
			return nil, false, nil
		}
		return nil, true, nil
	}
	var name string
	if err := node.Decode(&name); err != nil {
		return nil, false, err
	}
	return &name, false, nil
}

func (w *Workflow) resolveMutex() {
	if !w.mutexFromName {
		return
	}
	name := w.configName
	w.Mutex = &name
}

func validateWorkflowMutex(mutex *string, file, field string) error {
	if mutex == nil {
		return nil
	}
	if errs := validation.IsDNS1123Label(*mutex); len(errs) > 0 {
		return &Error{
			File:    file,
			Field:   field,
			Message: fmt.Sprintf("invalid mutex name %q: %s", *mutex, errs[0]),
		}
	}
	return nil
}
