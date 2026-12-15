// Package webhooks configures the GitHub webhook gateway.
package webhooks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Config is the webhook gateway configuration.
type Config struct {
	File  string `yaml:"-"`
	Raw   []byte `yaml:"-"`
	TLS   TLS    `yaml:"tls"`
	Repos []Repo `yaml:"repos"`
}

// TLS names the Secret that holds the gateway certificate.
type TLS struct {
	Secret string `yaml:"secret"`
}

// Repo is one repository the gateway accepts events for.
type Repo struct {
	URI     string   `yaml:"uri"`
	Events  []string `yaml:"events,omitempty"`
	Filters Filters  `yaml:"filters,omitempty"`
	Secret  string   `yaml:"secret"`
}

// Filters condition an event on JSON body properties.
type Filters struct {
	Require []Filter `yaml:"require,omitempty"`
	Reject  []Filter `yaml:"reject,omitempty"`
}

// Filter matches a JSON body property path against values.
type Filter struct {
	Path   string   `yaml:"path"`
	Values []string `yaml:"values"`
}

// Error reports the config file and field that failed validation.
type Error struct {
	File    string
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", e.File, e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", e.File, e.Field, e.Message)
}

// Load reads and validates one webhook gateway config file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{File: path, Message: err.Error()}
	}
	return loadConfig(path, data)
}

// LoadConfigMap reads and validates the config in the webhooks ConfigMap.
func LoadConfigMap(configMap *corev1.ConfigMap) (*Config, error) {
	if configMap == nil {
		return nil, &Error{File: ConfigMapName, Message: "ConfigMap is nil"}
	}

	source := fmt.Sprintf("ConfigMap %q in namespace %q key %q", configMap.Name, configMap.Namespace, ConfigMapKey)
	data, ok := configMap.Data[ConfigMapKey]
	if !ok {
		return nil, &Error{File: source, Message: fmt.Sprintf("missing key %q", ConfigMapKey)}
	}
	return loadConfig(source, []byte(data))
}

func loadConfig(source string, data []byte) (*Config, error) {
	var config Config
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return nil, &Error{File: source, Message: fmt.Sprintf("parse config: %v", err)}
	}
	config.File = source
	config.Raw = data

	if err := config.validate(); err != nil {
		return nil, err
	}
	return &config, nil
}

func (c *Config) validate() error {
	if c.TLS.Secret == "" {
		return c.error("tls.secret", "required")
	}
	if len(c.Repos) == 0 {
		return c.error("repos", "required")
	}

	seen := make(map[string]int, len(c.Repos))
	for index := range c.Repos {
		if err := c.validateRepo(index, seen); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateRepo(index int, seen map[string]int) error {
	field := fmt.Sprintf("repos[%d]", index)
	repo := &c.Repos[index]

	if repo.URI == "" {
		return c.error(field+".uri", "required")
	}
	normalized, err := normalizeURI(repo.URI)
	if err != nil {
		return c.error(field+".uri", err.Error())
	}
	repo.URI = normalized

	if previous, ok := seen[normalized]; ok {
		return c.error(
			field+".uri",
			fmt.Sprintf("duplicate repo URI %q, already used by repos[%d]", normalized, previous),
		)
	}
	seen[normalized] = index

	if repo.Secret == "" {
		return c.error(field+".secret", "required")
	}
	if errs := validation.IsDNS1123Subdomain(repo.Secret); len(errs) > 0 {
		return c.error(
			field+".secret",
			fmt.Sprintf("invalid secret name %q: %s", repo.Secret, strings.Join(errs, ", ")),
		)
	}

	events, err := c.normalizeEvents(repo.Events, field+".events")
	if err != nil {
		return err
	}
	repo.Events = events

	return c.validateFilters(field+".filters", repo.Filters)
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
		return c.error(field+".path", err.Error())
	}
	if len(filter.Values) == 0 {
		return c.error(field+".values", "required")
	}
	for index, value := range filter.Values {
		if value == "" {
			return c.error(fmt.Sprintf("%s.values[%d]", field, index), "value is empty")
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

func (c *Config) error(field, message string) *Error {
	return &Error{File: c.File, Field: field, Message: message}
}

// NormalizeURI removes the scheme, trailing slash, and .git suffix and
// lowercases a repository URI.
func NormalizeURI(raw string) (string, error) {
	return normalizeURI(raw)
}

func normalizeURI(raw string) (string, error) {
	uri := strings.TrimSpace(raw)
	if scheme, rest, ok := strings.Cut(uri, "://"); ok {
		if scheme == "" || strings.Contains(scheme, "/") {
			return "", fmt.Errorf("invalid URI %q: malformed scheme", raw)
		}
		uri = rest
	}
	if strings.Contains(uri, "://") {
		return "", fmt.Errorf("invalid URI %q: malformed scheme", raw)
	}
	uri = strings.ToLower(uri)
	uri = strings.TrimRight(uri, "/")
	uri = strings.TrimSuffix(uri, ".git")
	uri = strings.TrimRight(uri, "/")

	host, path, found := strings.Cut(uri, "/")
	if host == "" {
		return "", fmt.Errorf("invalid URI %q: missing host", raw)
	}
	if strings.HasSuffix(host, ":") || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return "", fmt.Errorf("invalid URI %q: invalid host", raw)
	}
	if !found || path == "" {
		return "", fmt.Errorf("invalid URI %q: missing path", raw)
	}
	return uri, nil
}

func (c *Config) normalizeEvents(events []string, field string) ([]string, error) {
	normalized := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))

	for index, event := range events {
		name := strings.ToLower(event)
		if err := validateEvent(name); err != nil {
			return nil, c.error(fmt.Sprintf("%s[%d]", field, index), err.Error())
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	return normalized, nil
}

func validateEvent(name string) error {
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
