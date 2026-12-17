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
	"github.com/zon/octoba/internal/version"
	"go.yaml.in/yaml/v4"
)

const (
	// DefaultOctobaNamespace is used when a config file does not set octobaNamespace.
	DefaultOctobaNamespace = "octoba"
	// DefaultPublishImageRepository is the plain Octoba image publish workflows use.
	DefaultPublishImageRepository = "ghcr.io/zon/octoba"
)

// DefaultWorkflowTTL is the cluster workflow TTL used when the cluster config does not set one.
const DefaultWorkflowTTL = 168 * time.Hour

const (
	// ConfigFile is the repository config path relative to the repository root.
	ConfigFile = ".octoba/config.yaml"
	// MaxWorkflowNameLength is the longest trigger workflow name.
	MaxWorkflowNameLength = 63
	// MaxScheduleNameLength is the longest schedule workflow name.
	MaxScheduleNameLength = 52

	configName            = "config"
	maxWorkflowNameLength = MaxWorkflowNameLength
	maxScheduleNameLength = MaxScheduleNameLength
	workflowHashLength    = 8
)

// Config is the parsed .octoba/config.yaml file.
type Config struct {
	File            string               `yaml:"-"`
	Name            string               `yaml:"-"`
	Context         string               `yaml:"context"`
	Namespace       string               `yaml:"namespace"`
	OctobaNamespace string               `yaml:"octobaNamespace"`
	Image           *Image               `yaml:"image"`
	PublishImage    *Image               `yaml:"publishImage"`
	Model           string               `yaml:"model"`
	Schemas         map[string]*Schema   `yaml:"schemas"`
	Git             Git                  `yaml:"git"`
	DeadLetter      *DeadLetter          `yaml:"deadLetter"`
	Secrets         []Secret             `yaml:"secrets"`
	Repos           []Repo               `yaml:"repos"`
	Webhooks        map[string]*Webhook  `yaml:"webhooks"`
	Triggers        map[string]*Workflow `yaml:"triggers"`
	Schedule        map[string]*Workflow `yaml:"schedule"`
}

// Image configures the container image a workflow uses.
type Image struct {
	Repository string `yaml:"repository" json:"repository"`
	Tag        string `yaml:"tag" json:"tag,omitempty"`
}

// DefaultPublishImage returns the plain Octoba image matching the running version.
func DefaultPublishImage() *Image {
	return &Image{
		Repository: DefaultPublishImageRepository,
		Tag:        strings.TrimPrefix(version.Get(), "v"),
	}
}

// UnmarshalYAML accepts a repository or repository:tag string or an image object.
func (i *Image) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var raw string
		if err := value.Decode(&raw); err != nil {
			return err
		}
		i.Repository, i.Tag = parseImage(raw)
		return nil
	case yaml.MappingNode:
		type image Image
		var parsed image
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*i = Image(parsed)
		return nil
	default:
		return fmt.Errorf("image must be a repository string or an object")
	}
}

func parseImage(raw string) (string, string) {
	image := strings.TrimSpace(raw)
	colon := strings.LastIndex(image, ":")
	slash := strings.LastIndex(image, "/")
	if colon <= slash {
		return image, ""
	}
	return image[:colon], image[colon+1:]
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
	Input          *Input        `yaml:"input"`
	EffectiveTTL   time.Duration `yaml:"-"`
	EffectiveModel string        `yaml:"-"`
	Out            []Output      `yaml:"out"`
	Secrets        []Secret      `yaml:"secrets"`
	Repos          []Repo        `yaml:"-"`

	deadLetterSet bool
	promptSet     bool
	subjectsSet   bool
	inputSet      bool
	mutexFromName bool
	explicitName  string
	configName    string
	nameResolved  bool
}

// Input validates a trigger's source body against a named schema.
type Input struct {
	Schema string `yaml:"schema" json:"schema,omitempty"`
}

// Set holds the repository config.
type Set struct {
	Configs         []*Config
	Context         string
	OctobaNamespace string
}

// Error reports the config file and field that failed validation.
type Error struct {
	File    string
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e.File == "" {
		if e.Field == "" {
			return e.Message
		}
		return fmt.Sprintf("%s: %s", e.Field, e.Message)
	}
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", e.File, e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", e.File, e.Field, e.Message)
}

// LoadOption changes how Load resolves cluster-provided defaults.
type LoadOption func(*loadOptions)

type loadOptions struct {
	workflowTTL          time.Duration
	repositoryIdentifier string
}

// WithWorkflowTTL sets the cluster config limits.workflowTTL default.
func WithWorkflowTTL(ttl time.Duration) LoadOption {
	return func(options *loadOptions) {
		options.workflowTTL = ttl
	}
}

// WithRepositoryIdentifier sets the identifier that prefixes default workflow names.
func WithRepositoryIdentifier(identifier string) LoadOption {
	return func(options *loadOptions) {
		options.repositoryIdentifier = identifier
	}
}

// Load reads and validates .octoba/config.yaml under root.
func Load(root string, options ...LoadOption) (*Set, error) {
	load := loadOptions{workflowTTL: DefaultWorkflowTTL, repositoryIdentifier: configName}
	for _, option := range options {
		option(&load)
	}
	if load.workflowTTL == 0 {
		load.workflowTTL = DefaultWorkflowTTL
	}
	if load.repositoryIdentifier == "" {
		load.repositoryIdentifier = configName
	}

	config, err := loadFile(root, load)
	if err != nil {
		return nil, err
	}

	set := &Set{
		Configs:         []*Config{config},
		Context:         config.Context,
		OctobaNamespace: config.OctobaNamespace,
	}
	if err := checkWorkflowNames(set); err != nil {
		return nil, err
	}

	return set, nil
}

func loadFile(root string, load loadOptions) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(root, ConfigFile))
	if err != nil {
		return nil, &Error{File: ConfigFile, Message: err.Error()}
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, &Error{File: ConfigFile, Message: fmt.Sprintf("parse config: %v", err)}
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(data, &fields); err != nil {
		return nil, &Error{File: ConfigFile, Message: fmt.Sprintf("parse config: %v", err)}
	}
	if _, ok := fields["workflows"]; ok {
		return nil, &Error{
			File:    ConfigFile,
			Field:   "workflows",
			Message: "has been replaced by triggers",
		}
	}

	config.File = ConfigFile
	config.Name = configName
	if config.Namespace == "" {
		return nil, &Error{File: ConfigFile, Field: "namespace", Message: "required"}
	}
	if config.OctobaNamespace == "" {
		config.OctobaNamespace = DefaultOctobaNamespace
	}
	if config.PublishImage == nil {
		config.PublishImage = DefaultPublishImage()
	}
	if err := config.resolveGit(); err != nil {
		return nil, err
	}
	if err := config.resolveSchemas(root); err != nil {
		return nil, err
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
	if err := config.ValidateWebhooks(); err != nil {
		return nil, err
	}
	if err := config.resolveWorkflowNames(load.repositoryIdentifier); err != nil {
		return nil, err
	}
	if err := config.resolveModels(); err != nil {
		return nil, err
	}
	if err := config.resolveSecrets(); err != nil {
		return nil, err
	}
	if err := config.validateWorkflows(load.workflowTTL); err != nil {
		return nil, err
	}
	if err := config.validateWorkflowSources(); err != nil {
		return nil, err
	}

	return &config, nil
}

func (c *Config) validateSubjectPatterns() error {
	for _, pattern := range triggerPatterns(c.Triggers) {
		if err := subjects.ValidatePattern(pattern); err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("triggers.%s", pattern),
				Message: err.Error(),
			}
		}

		workflow := c.Triggers[pattern]
		if workflow == nil {
			continue
		}
		for index, subject := range workflow.Subjects {
			if err := subjects.ValidatePattern(subject); err != nil {
				return &Error{
					File:    c.File,
					Field:   fmt.Sprintf("triggers.%s.subjects[%d]", pattern, index),
					Message: err.Error(),
				}
			}
		}
	}
	return nil
}

func (c *Config) validateWorkflowSources() error {
	if len(c.Triggers) > 0 || len(c.Schedule) > 0 || len(c.Webhooks) > 0 {
		return nil
	}
	return &Error{
		File:    c.File,
		Field:   "triggers",
		Message: "at least one trigger, schedule, or webhook is required",
	}
}

func (c *Config) validateWorkflows(workflowTTL time.Duration) error {
	if err := validateImage(c.Image, c.File, "image"); err != nil {
		return err
	}
	if err := validateImage(c.PublishImage, c.File, "publishImage"); err != nil {
		return err
	}
	if err := c.validateTopLevelDeadLetter(); err != nil {
		return err
	}

	for _, pattern := range triggerPatterns(c.Triggers) {
		if err := c.validateTrigger(pattern, c.Triggers[pattern], workflowTTL); err != nil {
			return err
		}
	}
	for _, expression := range scheduleExpressions(c.Schedule) {
		if err := c.validateSchedule(expression, c.Schedule[expression], workflowTTL); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateTrigger(pattern string, workflow *Workflow, workflowTTL time.Duration) error {
	if workflow == nil {
		workflow = &Workflow{}
		c.Triggers[pattern] = workflow
	}

	workflow.Subjects = subjects.AddPattern(workflow.Subjects, pattern)
	workflow.Repos = c.Repos

	prefix := fmt.Sprintf("triggers.%s", pattern)
	if err := c.validateWorkflowFields(prefix, workflow, workflowTTL); err != nil {
		return err
	}
	if err := c.validateInputSchema(prefix, workflow); err != nil {
		return err
	}
	if err := c.validateWorkflowDeadLetter(prefix, workflow); err != nil {
		return err
	}
	return c.validateOutputs(prefix, workflow, workflow.Subjects)
}

func (c *Config) validateWorkflowFields(prefix string, workflow *Workflow, workflowTTL time.Duration) error {
	field := func(name string) string {
		return prefix + "." + name
	}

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

	return validateWorkflowMutex(workflow.Mutex, c.File, field("mutex"))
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
	if err != nil || ttl <= 0 {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	return ttl, nil
}

// ResolveNames sets every trigger and schedule name from an explicit name or
// the repository identifier, then checks that the names are unique.
func (c *Config) ResolveNames(identifier string) error {
	if err := c.resolveWorkflowNames(identifier); err != nil {
		return err
	}
	return checkWorkflowNames(&Set{Configs: []*Config{c}})
}

func (c *Config) resolveWorkflowNames(identifier string) error {
	for _, pattern := range triggerPatterns(c.Triggers) {
		workflow := c.Triggers[pattern]
		if workflow == nil {
			workflow = &Workflow{}
			c.Triggers[pattern] = workflow
		}

		name, err := c.workflowName(identifier, pattern, workflow)
		if err != nil {
			return err
		}
		workflow.Name = name
		workflow.resolveMutex()
	}
	for _, expression := range scheduleExpressions(c.Schedule) {
		workflow := c.Schedule[expression]
		if workflow == nil {
			workflow = &Workflow{}
			c.Schedule[expression] = workflow
		}

		name, err := c.scheduleName(identifier, expression, workflow)
		if err != nil {
			return err
		}
		workflow.Name = name
		workflow.resolveMutex()
	}
	return nil
}

func (c *Config) workflowName(identifier, pattern string, workflow *Workflow) (string, error) {
	explicit := workflow.takeExplicitName()
	if explicit != "" {
		name, err := explicitWorkflowName(c.File, pattern, explicit)
		if err != nil {
			return "", err
		}
		workflow.configName = name
		return name, nil
	}

	raw := identifier + ":" + pattern
	name := normalizeWorkflowName(identifier + "-" + pattern)
	if len(name) > maxWorkflowNameLength {
		name = truncateWorkflowName(name, raw)
	}
	if name == "" {
		return "", workflowNameError(c.File, pattern, "workflow name is empty after normalization")
	}
	workflow.configName = configTriggerName(pattern)
	return name, nil
}

func (c *Config) scheduleName(identifier, expression string, workflow *Workflow) (string, error) {
	explicit := workflow.takeExplicitName()
	if explicit != "" {
		name, err := explicitScheduleName(c.File, expression, explicit)
		if err != nil {
			return "", err
		}
		workflow.configName = name
		return name, nil
	}

	raw := identifier + ":schedule:" + expression
	name := normalizeWorkflowName(identifier) + "-schedule-" + normalizeWorkflowName(expression)
	name = strings.Trim(name, "-")
	if len(name) > maxScheduleNameLength {
		name = truncateScheduleName(name, raw)
	}
	if name == "" {
		return "", scheduleNameError(c.File, expression, "workflow name is empty after normalization")
	}
	workflow.configName = configScheduleName(expression)
	return name, nil
}

func configTriggerName(pattern string) string {
	name := normalizeWorkflowName(pattern)
	if len(name) > maxWorkflowNameLength {
		name = truncateWorkflowName(name, pattern)
	}
	return name
}

func configScheduleName(expression string) string {
	name := strings.Trim("schedule-"+normalizeWorkflowName(expression), "-")
	if len(name) > maxScheduleNameLength {
		name = truncateScheduleName(name, "schedule:"+expression)
	}
	return name
}

func (w *Workflow) takeExplicitName() string {
	if !w.nameResolved {
		w.explicitName = w.Name
		w.nameResolved = true
	}
	return w.explicitName
}

func explicitWorkflowName(file, pattern, explicit string) (string, error) {
	return explicitName(file, triggerNameField(pattern), explicit, maxWorkflowNameLength)
}

func explicitScheduleName(file, expression, explicit string) (string, error) {
	return explicitName(file, scheduleNameField(expression), explicit, maxScheduleNameLength)
}

func explicitName(file, field, explicit string, maxLength int) (string, error) {
	name := normalizeWorkflowName(explicit)
	if name == "" {
		return "", &Error{File: file, Field: field, Message: "workflow name is empty after normalization"}
	}
	if len(name) > maxLength {
		return "", &Error{
			File:    file,
			Field:   field,
			Message: fmt.Sprintf("workflow name %q is longer than %d characters after normalization", name, maxLength),
		}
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
	return truncateName(normalized, raw, maxWorkflowNameLength)
}

func truncateScheduleName(normalized, raw string) string {
	return truncateName(normalized, raw, maxScheduleNameLength)
}

func truncateName(normalized, raw string, maxLength int) string {
	maxPrefixLength := maxLength - 1 - workflowHashLength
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
		for _, pattern := range triggerPatterns(config.Triggers) {
			workflow := config.Triggers[pattern]
			if workflow == nil {
				continue
			}

			owner := fmt.Sprintf("%s (trigger %s)", config.File, pattern)
			if previous, ok := owners[workflow.Name]; ok {
				return workflowNameError(
					config.File,
					pattern,
					fmt.Sprintf("workflow name %q conflicts with %s; set an explicit name on one workflow", workflow.Name, previous),
				)
			}
			owners[workflow.Name] = owner
		}
		for _, expression := range scheduleExpressions(config.Schedule) {
			workflow := config.Schedule[expression]
			if workflow == nil {
				continue
			}

			owner := fmt.Sprintf("%s (schedule %s)", config.File, expression)
			if previous, ok := owners[workflow.Name]; ok {
				return scheduleNameError(
					config.File,
					expression,
					fmt.Sprintf("workflow name %q conflicts with %s; set an explicit name on one workflow", workflow.Name, previous),
				)
			}
			owners[workflow.Name] = owner
		}
	}
	return nil
}

func triggerPatterns(triggers map[string]*Workflow) []string {
	patterns := make([]string, 0, len(triggers))
	for pattern := range triggers {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)
	return patterns
}

func workflowNameError(file, pattern, message string) *Error {
	return &Error{
		File:    file,
		Field:   triggerNameField(pattern),
		Message: message,
	}
}

func scheduleNameError(file, expression, message string) *Error {
	return &Error{
		File:    file,
		Field:   scheduleNameField(expression),
		Message: message,
	}
}

func triggerNameField(pattern string) string {
	return fmt.Sprintf("triggers.%s.name", pattern)
}

func scheduleNameField(expression string) string {
	return fmt.Sprintf("schedule.%s.name", expression)
}
