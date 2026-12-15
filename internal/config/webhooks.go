package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/zon/octoba/internal/subjects"
)

// Webhook publishes matching GitHub events for a config's repository.
type Webhook struct {
	Events  []string `yaml:"events" json:"events,omitempty"`
	Filters Filters  `yaml:"filters" json:"filters,omitempty"`
}

// Filters condition an event on JSON body properties.
type Filters struct {
	Require []Filter `yaml:"require,omitempty" json:"require,omitempty"`
	Reject  []Filter `yaml:"reject,omitempty" json:"reject,omitempty"`
}

// Filter matches a JSON body property path against values.
type Filter struct {
	Path   string   `yaml:"path" json:"path"`
	Values []string `yaml:"values" json:"values"`
}

func (c *Config) validateWebhooks() error {
	for _, subject := range webhookSubjects(c.Webhooks) {
		field := "webhooks." + subject
		if err := subjects.ValidateSubject(subject); err != nil {
			return &Error{File: c.File, Field: field, Message: err.Error()}
		}

		webhook := c.Webhooks[subject]
		if webhook == nil {
			webhook = &Webhook{}
			c.Webhooks[subject] = webhook
		}
		events, err := c.normalizeWebhookEvents(webhook.Events, field+".events")
		if err != nil {
			return err
		}
		webhook.Events = events
		if err := c.validateFilters(field+".filters", webhook.Filters); err != nil {
			return err
		}
	}
	return nil
}

func webhookSubjects(webhooks map[string]*Webhook) []string {
	subjects := make([]string, 0, len(webhooks))
	for subject := range webhooks {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	return subjects
}

func (c *Config) normalizeWebhookEvents(events []string, field string) ([]string, error) {
	normalized := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))

	for index, event := range events {
		name := strings.ToLower(event)
		if err := validateWebhookEvent(name); err != nil {
			return nil, &Error{
				File:    c.File,
				Field:   fmt.Sprintf("%s[%d]", field, index),
				Message: err.Error(),
			}
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	return normalized, nil
}

func validateWebhookEvent(name string) error {
	if name == "" {
		return fmt.Errorf("event name is empty")
	}
	if strings.ContainsAny(name, ".*>") {
		return fmt.Errorf("event name %q contains a dot, wildcard, or greater-than sign", name)
	}
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return fmt.Errorf("event name %q contains whitespace", name)
	}
	return nil
}

func (c *Config) validateFilters(field string, filters Filters) error {
	if err := c.validateFilterEntries(field+".require", filters.Require); err != nil {
		return err
	}
	return c.validateFilterEntries(field+".reject", filters.Reject)
}

func (c *Config) validateFilterEntries(field string, entries []Filter) error {
	for index := range entries {
		if err := c.validateFilter(fmt.Sprintf("%s[%d]", field, index), &entries[index]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateFilter(field string, filter *Filter) error {
	if err := validateFilterPath(filter.Path); err != nil {
		return &Error{File: c.File, Field: field + ".path", Message: err.Error()}
	}
	if len(filter.Values) == 0 {
		return &Error{File: c.File, Field: field + ".values", Message: "required"}
	}
	for index, value := range filter.Values {
		if value == "" {
			return &Error{File: c.File, Field: fmt.Sprintf("%s.values[%d]", field, index), Message: "value is empty"}
		}
	}
	return nil
}

func validateFilterPath(path string) error {
	if path == "" {
		return errors.New("required")
	}
	for _, segment := range strings.Split(path, ".") {
		if segment == "" {
			return fmt.Errorf("path %q has an empty segment", path)
		}
	}
	return nil
}
