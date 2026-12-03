package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultOctobaNamespace is used when a config file does not set octobaNamespace.
const DefaultOctobaNamespace = "octoba"

const (
	maxConfigNameLength   = 63
	maxWorkflowNameLength = 63
	workflowHashLength    = 8
)

// Config is one parsed .octoba/*.yaml file.
type Config struct {
	File            string               `yaml:"-"`
	Name            string               `yaml:"-"`
	Namespace       string               `yaml:"namespace"`
	OctobaNamespace string               `yaml:"octobaNamespace"`
	Workflows       map[string]*Workflow `yaml:"workflows"`
}

// Workflow is one subject pattern mapped to a workflow.
type Workflow struct {
	Name string `yaml:"name"`
}

// Set holds every config file found under .octoba.
type Set struct {
	Configs         []*Config
	OctobaNamespace string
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

// Load reads and validates every .octoba/*.yaml file under root.
func Load(root string) (*Set, error) {
	dir := filepath.Join(root, ".octoba")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read config files: %w", err)
	}

	set := &Set{}
	firstFile := ""
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}

		config, err := loadFile(dir, entry.Name())
		if err != nil {
			return nil, err
		}

		if len(set.Configs) == 0 {
			set.OctobaNamespace = config.OctobaNamespace
			firstFile = config.File
		} else if config.OctobaNamespace != set.OctobaNamespace {
			return nil, &Error{
				File:  config.File,
				Field: "octobaNamespace",
				Message: fmt.Sprintf(
					"%q conflicts with %q from %s",
					config.OctobaNamespace,
					set.OctobaNamespace,
					firstFile,
				),
			}
		}

		set.Configs = append(set.Configs, config)
	}

	if err := checkWorkflowNames(set); err != nil {
		return nil, err
	}

	return set, nil
}

func loadFile(dir, fileName string) (*Config, error) {
	file := filepath.Join(".octoba", fileName)
	name := strings.TrimSuffix(fileName, ".yaml")
	if len(name) > maxConfigNameLength {
		return nil, &Error{
			File:    file,
			Field:   "name",
			Message: fmt.Sprintf("config name %q is longer than %d characters", name, maxConfigNameLength),
		}
	}

	data, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return nil, &Error{File: file, Message: err.Error()}
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, &Error{File: file, Message: fmt.Sprintf("parse config: %v", err)}
	}

	config.File = file
	config.Name = name
	if config.Namespace == "" {
		return nil, &Error{File: file, Field: "namespace", Message: "required"}
	}
	if config.OctobaNamespace == "" {
		config.OctobaNamespace = DefaultOctobaNamespace
	}
	if err := config.resolveWorkflowNames(); err != nil {
		return nil, err
	}

	return &config, nil
}

func (c *Config) resolveWorkflowNames() error {
	for _, pattern := range workflowPatterns(c.Workflows) {
		workflow := c.Workflows[pattern]
		if workflow == nil {
			workflow = &Workflow{}
			c.Workflows[pattern] = workflow
		}

		name, err := c.workflowName(pattern, workflow.Name)
		if err != nil {
			return err
		}
		workflow.Name = name
	}
	return nil
}

func (c *Config) workflowName(pattern, explicit string) (string, error) {
	if explicit != "" {
		return explicitWorkflowName(c.File, pattern, explicit)
	}

	raw := c.Name + ":" + pattern
	name := normalizeWorkflowName(c.Name + "-" + pattern)
	if len(name) > maxWorkflowNameLength {
		name = truncateWorkflowName(name, raw)
	}
	if name == "" {
		return "", workflowNameError(c.File, pattern, "workflow name is empty after normalization")
	}
	return name, nil
}

func explicitWorkflowName(file, pattern, explicit string) (string, error) {
	name := normalizeWorkflowName(explicit)
	if name == "" {
		return "", workflowNameError(file, pattern, "workflow name is empty after normalization")
	}
	if len(name) > maxWorkflowNameLength {
		return "", workflowNameError(
			file,
			pattern,
			fmt.Sprintf("workflow name %q is longer than %d characters after normalization", name, maxWorkflowNameLength),
		)
	}
	return name, nil
}

func normalizeWorkflowName(value string) string {
	var normalized strings.Builder
	normalized.Grow(len(value))

	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			normalized.WriteRune(char)
			continue
		}
		normalized.WriteByte('-')
	}

	return strings.Trim(normalized.String(), "-")
}

func truncateWorkflowName(normalized, raw string) string {
	maxPrefixLength := maxWorkflowNameLength - 1 - workflowHashLength
	prefix := strings.TrimRight(normalized[:maxPrefixLength], "-")
	return prefix + "-" + shortHash(raw)
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:workflowHashLength]
}

func checkWorkflowNames(set *Set) error {
	owners := make(map[string]string)
	for _, config := range set.Configs {
		for _, pattern := range workflowPatterns(config.Workflows) {
			workflow := config.Workflows[pattern]
			if workflow == nil {
				continue
			}

			owner := fmt.Sprintf("%s (%s)", config.File, pattern)
			if previous, ok := owners[workflow.Name]; ok {
				return workflowNameError(
					config.File,
					pattern,
					fmt.Sprintf("workflow name %q conflicts with %s; set an explicit name on one workflow", workflow.Name, previous),
				)
			}
			owners[workflow.Name] = owner
		}
	}
	return nil
}

func workflowPatterns(workflows map[string]*Workflow) []string {
	patterns := make([]string, 0, len(workflows))
	for pattern := range workflows {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)
	return patterns
}

func workflowNameError(file, pattern, message string) *Error {
	return &Error{
		File:    file,
		Field:   fmt.Sprintf("workflows.%s.name", pattern),
		Message: message,
	}
}
