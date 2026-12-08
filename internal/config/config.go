package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

// DefaultOctobaNamespace is used when a config file does not set octobaNamespace.
const DefaultOctobaNamespace = "octoba"

// DefaultWorkflowTTL is the cluster workflow TTL used when the cluster config does not set one.
const DefaultWorkflowTTL = 168 * time.Hour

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
	Image           *Image               `yaml:"image"`
	Model           string               `yaml:"model"`
	DeadLetter      *DeadLetter          `yaml:"deadLetter"`
	Secrets         []Secret             `yaml:"secrets"`
	Repos           []Repo               `yaml:"repos"`
	Workflows       map[string]*Workflow `yaml:"workflows"`
}

// Image configures the container image a workflow uses.
type Image struct {
	Repository string `yaml:"repository"`
	Tag        string `yaml:"tag"`
}

// Workflow is one subject pattern mapped to a workflow.
type Workflow struct {
	Name           string        `yaml:"name"`
	Subjects       []string      `yaml:"subjects"`
	Prompt         string        `yaml:"prompt"`
	Command        []string      `yaml:"command"`
	Args           []string      `yaml:"args"`
	Image          *Image        `yaml:"image"`
	Model          string        `yaml:"model"`
	DeadLetter     *DeadLetter   `yaml:"deadLetter"`
	TTL            string        `yaml:"ttl"`
	Mutex          *string       `yaml:"mutex"`
	EffectiveTTL   time.Duration `yaml:"-"`
	EffectiveModel string        `yaml:"-"`
	Out            []Output      `yaml:"out"`
	Secrets        []Secret      `yaml:"secrets"`
	Repos          []Repo        `yaml:"-"`

	deadLetterSet bool
	promptSet     bool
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

// LoadOption changes how Load resolves cluster-provided defaults.
type LoadOption func(*loadOptions)

type loadOptions struct {
	workflowTTL time.Duration
}

// WithWorkflowTTL sets the cluster config limits.workflowTTL default.
func WithWorkflowTTL(ttl time.Duration) LoadOption {
	return func(options *loadOptions) {
		options.workflowTTL = ttl
	}
}

// Load reads and validates every .octoba/*.yaml file under root.
func Load(root string, options ...LoadOption) (*Set, error) {
	load := loadOptions{workflowTTL: DefaultWorkflowTTL}
	for _, option := range options {
		option(&load)
	}
	if load.workflowTTL == 0 {
		load.workflowTTL = DefaultWorkflowTTL
	}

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

		config, err := loadFile(dir, entry.Name(), load.workflowTTL)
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

func loadFile(dir, fileName string, workflowTTL time.Duration) (*Config, error) {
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
	if err := config.validateInputMappings(); err != nil {
		return nil, err
	}
	if err := config.resolveRepos(); err != nil {
		return nil, err
	}
	if err := config.validateSubjectPatterns(); err != nil {
		return nil, err
	}
	if err := config.resolveWorkflowNames(); err != nil {
		return nil, err
	}
	if err := config.resolveModels(); err != nil {
		return nil, err
	}
	if err := config.resolveSecrets(); err != nil {
		return nil, err
	}
	if err := config.validateWorkflows(workflowTTL); err != nil {
		return nil, err
	}

	return &config, nil
}

func (c *Config) validateSubjectPatterns() error {
	for _, pattern := range workflowPatterns(c.Workflows) {
		if err := subjects.ValidatePattern(pattern); err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("workflows.%s", pattern),
				Message: err.Error(),
			}
		}

		workflow := c.Workflows[pattern]
		if workflow == nil {
			continue
		}
		for index, subject := range workflow.Subjects {
			if err := subjects.ValidatePattern(subject); err != nil {
				return &Error{
					File:    c.File,
					Field:   fmt.Sprintf("workflows.%s.subjects[%d]", pattern, index),
					Message: err.Error(),
				}
			}
		}
	}
	return nil
}

func (c *Config) validateWorkflows(workflowTTL time.Duration) error {
	if err := validateImage(c.Image, c.File, "image"); err != nil {
		return err
	}
	if err := c.validateTopLevelDeadLetter(); err != nil {
		return err
	}

	for _, pattern := range workflowPatterns(c.Workflows) {
		if err := c.validateWorkflow(pattern, c.Workflows[pattern], workflowTTL); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateWorkflow(pattern string, workflow *Workflow, workflowTTL time.Duration) error {
	field := func(name string) string {
		return fmt.Sprintf("workflows.%s.%s", pattern, name)
	}

	workflow.Subjects = subjects.AddPattern(workflow.Subjects, pattern)
	workflow.Repos = c.Repos

	commandSet := len(workflow.Command) > 0
	if commandSet && workflow.promptSet {
		return &Error{
			File:    c.File,
			Field:   field("prompt"),
			Message: "prompt and command are mutually exclusive",
		}
	}
	if workflow.promptSet {
		if strings.TrimSpace(workflow.Prompt) == "" {
			return &Error{File: c.File, Field: field("prompt"), Message: "required"}
		}
		if len(workflow.Args) > 0 {
			return &Error{
				File:    c.File,
				Field:   field("args"),
				Message: "must not be set with prompt",
			}
		}
	} else if !commandSet || strings.TrimSpace(workflow.Command[0]) == "" {
		return &Error{File: c.File, Field: field("command"), Message: "required"}
	}

	if workflow.Image != nil {
		if err := validateImage(workflow.Image, c.File, field("image")); err != nil {
			return err
		}
	} else {
		workflow.Image = c.Image
	}

	ttl, err := workflowTTLValue(workflow.TTL, workflowTTL)
	if err != nil {
		return &Error{File: c.File, Field: field("ttl"), Message: err.Error()}
	}
	workflow.EffectiveTTL = ttl

	if err := validateWorkflowMutex(workflow.Mutex, c.File, field("mutex")); err != nil {
		return err
	}

	if err := c.validateWorkflowDeadLetter(pattern, workflow); err != nil {
		return err
	}

	return c.validateOutputs(pattern, workflow)
}

func validateImage(image *Image, file, field string) error {
	if image == nil || image.Repository != "" {
		return nil
	}
	return &Error{File: file, Field: field + ".repository", Message: "required"}
}

func workflowTTLValue(value string, clusterTTL time.Duration) (time.Duration, error) {
	if value == "" {
		return clusterTTL, nil
	}

	ttl, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	return ttl, nil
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
