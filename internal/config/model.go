package config

import (
	"fmt"
	"strings"
)

func (c *Config) resolveModels() error {
	if err := validateModel(c.Model, c.File, "model"); err != nil {
		return err
	}

	for _, pattern := range triggerPatterns(c.Triggers) {
		workflow := c.Triggers[pattern]
		if workflow == nil {
			continue
		}

		if err := c.resolveWorkflowModel(workflow, fmt.Sprintf("triggers.%s.model", pattern)); err != nil {
			return err
		}
	}

	for _, expression := range scheduleExpressions(c.Schedule) {
		workflow := c.Schedule[expression]
		if workflow == nil {
			continue
		}

		if err := c.resolveWorkflowModel(workflow, fmt.Sprintf("schedule.%s.model", expression)); err != nil {
			return err
		}
	}

	return nil
}

func (c *Config) resolveWorkflowModel(workflow *Workflow, field string) error {
	if err := validateModel(workflow.Model, c.File, field); err != nil {
		return err
	}

	workflow.EffectiveModel = workflow.Model
	if workflow.EffectiveModel == "" {
		workflow.EffectiveModel = c.Model
	}
	return nil
}

func validateModel(model, file, field string) error {
	if model == "" {
		return nil
	}

	provider, name, ok := strings.Cut(model, "/")
	if !ok {
		return &Error{
			File:    file,
			Field:   field,
			Message: fmt.Sprintf("model %q must use <provider>/<model>", model),
		}
	}
	if provider == "" {
		return &Error{File: file, Field: field, Message: "model provider is empty"}
	}
	if name == "" {
		return &Error{File: file, Field: field, Message: "model name is empty"}
	}

	return nil
}
