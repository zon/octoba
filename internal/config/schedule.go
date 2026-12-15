package config

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

func (c *Config) validateSchedule(expression string, workflow *Workflow, workflowTTL time.Duration) error {
	if workflow == nil {
		workflow = &Workflow{}
		c.Schedule[expression] = workflow
	}

	field := "schedule." + expression
	if strings.TrimSpace(expression) == "" {
		return &Error{File: c.File, Field: field, Message: "cron expression is required"}
	}
	if strings.HasPrefix(expression, "TZ=") || strings.HasPrefix(expression, "CRON_TZ=") {
		return &Error{File: c.File, Field: field, Message: "cron expression must be interpreted in UTC"}
	}
	if _, err := cron.ParseStandard(expression); err != nil {
		return &Error{
			File:    c.File,
			Field:   field,
			Message: fmt.Sprintf("invalid cron expression %q: %v", expression, err),
		}
	}

	if workflow.subjectsSet || len(workflow.Subjects) > 0 {
		return &Error{
			File:    c.File,
			Field:   field + ".subjects",
			Message: "must not be set on a schedule",
		}
	}
	if workflow.inputSet || workflow.Input != nil {
		return &Error{
			File:    c.File,
			Field:   field + ".input",
			Message: "must not be set on a schedule",
		}
	}

	workflow.Repos = c.Repos
	if err := c.validateWorkflowFields(field, workflow, workflowTTL); err != nil {
		return err
	}
	if err := c.validateWorkflowDeadLetter(field, workflow); err != nil {
		return err
	}
	return c.validateOutputs(field, workflow, nil)
}

func scheduleExpressions(schedule map[string]*Workflow) []string {
	expressions := make([]string, 0, len(schedule))
	for expression := range schedule {
		expressions = append(expressions, expression)
	}
	sort.Strings(expressions)
	return expressions
}
