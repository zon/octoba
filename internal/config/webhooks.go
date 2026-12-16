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

// ValidateWebhooks validates and normalizes the config's webhook map.
func (c *Config) ValidateWebhooks() error {
	for _, subject := range webhookSubjects(c.Webhooks) {
		field := "webhooks." + subject
		if err := ValidateWebhookSubject(subject); err != nil {
			return &Error{File: c.File, Field: field, Message: err.Error()}
		}

		webhook := c.Webhooks[subject]
		if webhook == nil {
			webhook = &Webhook{}
			c.Webhooks[subject] = webhook
		}
		events, err := NormalizeWebhookEvents(webhook.Events, field+".events")
		if err != nil {
			return c.webhookError(err)
		}
		webhook.Events = events
		if err := ValidateWebhookFilters(webhook.Filters, field+".filters"); err != nil {
			return c.webhookError(err)
		}
	}
	return nil
}

func (c *Config) webhookError(err error) error {
	var fieldErr *webhookFieldError
	if errors.As(err, &fieldErr) {
		return &Error{File: c.File, Field: fieldErr.field, Message: fieldErr.message}
	}
	return &Error{File: c.File, Message: err.Error()}
}

type webhookFieldError struct {
	field   string
	message string
}

func (e *webhookFieldError) Error() string {
	if e.field == "" {
		return e.message
	}
	return fmt.Sprintf("%s: %s", e.field, e.message)
}

func webhookSubjects(webhooks map[string]*Webhook) []string {
	subjects := make([]string, 0, len(webhooks))
	for subject := range webhooks {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	return subjects
}

// ValidateWebhookSubject reports whether subject is an exact NATS subject.
func ValidateWebhookSubject(subject string) error {
	return subjects.ValidateSubject(subject)
}

// NormalizeWebhookEvents validates webhook event names, lowercases them, and
// removes repeats. The field argument is the base path used in errors.
func NormalizeWebhookEvents(events []string, field string) ([]string, error) {
	normalized := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))

	for index, event := range events {
		name := strings.ToLower(event)
		if err := validateWebhookEvent(name); err != nil {
			return nil, &webhookFieldError{
				field:   fmt.Sprintf("%s[%d]", field, index),
				message: err.Error(),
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

// ValidateWebhookFilters validates webhook filter entries. The field argument
// is the base path used in errors.
func ValidateWebhookFilters(filters Filters, field string) error {
	if err := validateFilterEntries(field+".require", filters.Require); err != nil {
		return err
	}
	return validateFilterEntries(field+".reject", filters.Reject)
}

func validateFilterEntries(field string, entries []Filter) error {
	for index := range entries {
		if err := validateFilter(fmt.Sprintf("%s[%d]", field, index), &entries[index]); err != nil {
			return err
		}
	}
	return nil
}

func validateFilter(field string, filter *Filter) error {
	if err := validateFilterPath(filter.Path); err != nil {
		return &webhookFieldError{field: field + ".path", message: err.Error()}
	}
	if len(filter.Values) == 0 {
		return &webhookFieldError{field: field + ".values", message: "required"}
	}
	for index, value := range filter.Values {
		if value == "" {
			return &webhookFieldError{
				field:   fmt.Sprintf("%s.values[%d]", field, index),
				message: "value is empty",
			}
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
