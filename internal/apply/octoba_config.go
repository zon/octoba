package apply

import (
	"fmt"
	"sort"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/subjects"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// OctobaConfigAPIVersion is the API version of an OctobaConfig resource.
	OctobaConfigAPIVersion = "octoba.io/v1alpha1"
	// OctobaConfigKind is the kind of an OctobaConfig resource.
	OctobaConfigKind = "OctobaConfig"
)

// OctobaConfig is the custom resource that holds one repository config.
type OctobaConfig struct {
	metav1.TypeMeta   `json:",inline" yaml:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	Spec              OctobaConfigSpec   `json:"spec" yaml:"spec"`
	Status            OctobaConfigStatus `json:"status,omitempty" yaml:"status,omitempty"`
}

// OctobaConfigStatus is the applied state the controller writes.
type OctobaConfigStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty" yaml:"observedGeneration,omitempty"`
	Conditions         []OctobaCondition  `json:"conditions,omitempty" yaml:"conditions,omitempty"`
	Epoch              string             `json:"epoch,omitempty" yaml:"epoch,omitempty"`
	Consumer           string             `json:"consumer,omitempty" yaml:"consumer,omitempty"`
	Resume             uint64             `json:"resume,omitempty" yaml:"resume,omitempty"`
	RegisteredSubjects []string           `json:"registeredSubjects,omitempty" yaml:"registeredSubjects,omitempty"`
	Patterns           subjects.Sequences `json:"patterns,omitempty" yaml:"patterns,omitempty"`
}

// OctobaCondition is one status condition on an OctobaConfig.
type OctobaCondition struct {
	Type               string      `json:"type" yaml:"type"`
	Status             string      `json:"status" yaml:"status"`
	Reason             string      `json:"reason,omitempty" yaml:"reason,omitempty"`
	Message            string      `json:"message,omitempty" yaml:"message,omitempty"`
	LastTransitionTime metav1.Time `json:"lastTransitionTime,omitempty" yaml:"lastTransitionTime,omitempty"`
	ObservedGeneration int64       `json:"observedGeneration,omitempty" yaml:"observedGeneration,omitempty"`
}

// OctobaConfigSpec holds the resolved repository config.
type OctobaConfigSpec struct {
	OctobaNamespace string                    `json:"octobaNamespace" yaml:"octobaNamespace"`
	Image           *OctobaImage              `json:"image,omitempty" yaml:"image,omitempty"`
	PublishImage    *OctobaImage              `json:"publishImage,omitempty" yaml:"publishImage,omitempty"`
	Model           string                    `json:"model,omitempty" yaml:"model,omitempty"`
	Schemas         map[string]map[string]any `json:"schemas,omitempty" yaml:"schemas,omitempty"`
	DeadLetter      *OctobaDeadLetter         `json:"deadLetter,omitempty" yaml:"deadLetter,omitempty"`
	OpenCodeSecret  string                    `json:"openCodeSecret,omitempty" yaml:"openCodeSecret,omitempty"`
	Secrets         []OctobaSecret            `json:"secrets,omitempty" yaml:"secrets,omitempty"`
	Git             *OctobaGit                `json:"git,omitempty" yaml:"git,omitempty"`
	Repos           []OctobaRepo              `json:"repos,omitempty" yaml:"repos,omitempty"`
	Webhooks        []OctobaWebhook           `json:"webhooks,omitempty" yaml:"webhooks,omitempty"`
	Triggers        []OctobaTrigger           `json:"triggers,omitempty" yaml:"triggers,omitempty"`
	Schedule        []OctobaSchedule          `json:"schedule,omitempty" yaml:"schedule,omitempty"`
}

// OctobaWorkflow holds the workflow fields shared by triggers and schedules.
type OctobaWorkflow struct {
	Name       string            `json:"name" yaml:"name"`
	Subjects   []string          `json:"subjects,omitempty" yaml:"subjects,omitempty"`
	Cron       string            `json:"cron,omitempty" yaml:"cron,omitempty"`
	Input      *OctobaInput      `json:"input,omitempty" yaml:"input,omitempty"`
	Prompt     string            `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Command    []string          `json:"command,omitempty" yaml:"command,omitempty"`
	Args       []string          `json:"args,omitempty" yaml:"args,omitempty"`
	Image      *OctobaImage      `json:"image,omitempty" yaml:"image,omitempty"`
	Model      string            `json:"model,omitempty" yaml:"model,omitempty"`
	DeadLetter *OctobaDeadLetter `json:"deadLetter" yaml:"deadLetter"`
	TTL        string            `json:"ttl,omitempty" yaml:"ttl,omitempty"`
	Mutex      string            `json:"mutex,omitempty" yaml:"mutex,omitempty"`
	Out        []OctobaOutput    `json:"out,omitempty" yaml:"out,omitempty"`
	Secrets    []OctobaSecret    `json:"secrets,omitempty" yaml:"secrets,omitempty"`
}

// OctobaTrigger is one resolved subject-triggered workflow.
type OctobaTrigger = OctobaWorkflow

// OctobaSchedule is one resolved cron-scheduled workflow.
type OctobaSchedule = OctobaWorkflow

// OctobaImage configures the container image a workflow uses.
type OctobaImage = config.Image

// OctobaDeadLetter configures where a workflow publishes a message it cannot process.
type OctobaDeadLetter = config.DeadLetter

// OctobaSecret is one Kubernetes Secret mount for a workflow.
type OctobaSecret = config.Secret

// OctobaGit holds the resolved Git author and committer identity.
type OctobaGit = config.Git

// OctobaRepo is one Git repository the work step clones.
type OctobaRepo = config.Repo

// OctobaInput is the schema reference that validates a trigger's source body.
type OctobaInput = config.Input

// OctobaOutput is one workflow output.
type OctobaOutput = config.Output

// OctobaWebhook is one resolved GitHub webhook route for a repository.
type OctobaWebhook struct {
	Subject string         `json:"subject" yaml:"subject"`
	Events  []string       `json:"events,omitempty" yaml:"events,omitempty"`
	Filters config.Filters `json:"filters,omitempty" yaml:"filters,omitempty"`
}

// OctobaConfigWorkflow is the resolved workflow type stored in an OctobaConfig.
type OctobaConfigWorkflow = OctobaWorkflow

// ConvertConfig converts a loaded repository config to an OctobaConfig. An
// explicit openCodeSecret overrides the name derived from an effective model.
func ConvertConfig(cfg *config.Config, identity repository.Identity, openCodeSecret ...string) (*OctobaConfig, error) {
	return RenderOctobaConfig(cfg, identity, openCodeSecret...)
}

// RenderOctobaConfig converts a loaded repository config to an OctobaConfig.
func RenderOctobaConfig(cfg *config.Config, identity repository.Identity, openCodeSecret ...string) (*OctobaConfig, error) {
	if cfg == nil {
		return nil, fmt.Errorf("convert OctobaConfig: config is nil")
	}
	if err := cfg.ValidateWebhooks(); err != nil {
		return nil, err
	}
	if err := cfg.ResolveNames(identity.Identifier); err != nil {
		return nil, err
	}

	secret := ""
	if len(openCodeSecret) > 0 {
		secret = openCodeSecret[0]
	} else if configHasModel(cfg) {
		secret = RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
	}

	publishImage := cfg.PublishImage
	if publishImage == nil {
		publishImage = config.DefaultPublishImage()
	}

	git := cfg.Git
	if err := git.User.Resolve("git.user"); err != nil {
		if configErr, ok := err.(*config.Error); ok {
			configErr.File = cfg.File
		}
		return nil, err
	}

	return &OctobaConfig{
		TypeMeta: metav1.TypeMeta{
			APIVersion: OctobaConfigAPIVersion,
			Kind:       OctobaConfigKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        identity.Identifier,
			Namespace:   cfg.Namespace,
			Labels:      ResourceLabels(identity, cfg.Name),
			Annotations: ResourceAnnotations(identity),
		},
		Spec: OctobaConfigSpec{
			OctobaNamespace: cfg.OctobaNamespace,
			Image:           convertImage(cfg.Image),
			PublishImage:    convertImage(publishImage),
			Model:           cfg.Model,
			Schemas:         convertSchemas(cfg.Schemas),
			DeadLetter:      convertDeadLetter(cfg.DeadLetter),
			OpenCodeSecret:  secret,
			Secrets:         convertSecrets(cfg.Secrets),
			Git:             convertGit(git),
			Repos:           convertRepos(cfg.Repos),
			Webhooks:        convertWebhooks(cfg),
			Triggers:        convertTriggers(cfg),
			Schedule:        convertSchedules(cfg),
		},
	}, nil
}

// ConvertConfigSet converts every loaded repository config to an OctobaConfig.
func ConvertConfigSet(set *config.Set, identity repository.Identity) ([]*OctobaConfig, error) {
	if set == nil {
		return nil, fmt.Errorf("convert OctobaConfig set: config set is nil")
	}

	converted := make([]*OctobaConfig, 0, len(set.Configs))
	seen := make(map[string]struct{}, len(set.Configs))
	for _, cfg := range set.Configs {
		resource, err := ConvertConfig(cfg, identity)
		if err != nil {
			return nil, err
		}
		key := resource.Namespace + "/" + resource.Name
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("convert OctobaConfig set: duplicate OctobaConfig %q in namespace %q", resource.Name, resource.Namespace)
		}
		seen[key] = struct{}{}
		converted = append(converted, resource)
	}
	return converted, nil
}

func configHasModel(cfg *config.Config) bool {
	if cfg.Model != "" {
		return true
	}
	for _, workflow := range cfg.Triggers {
		if workflowHasModel(workflow) {
			return true
		}
	}
	for _, workflow := range cfg.Schedule {
		if workflowHasModel(workflow) {
			return true
		}
	}
	return false
}

func workflowHasModel(workflow *config.Workflow) bool {
	return workflow != nil && (workflow.Model != "" || workflow.EffectiveModel != "")
}

func convertWebhooks(cfg *config.Config) []OctobaWebhook {
	subjects := make([]string, 0, len(cfg.Webhooks))
	for subject := range cfg.Webhooks {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)

	webhooks := make([]OctobaWebhook, 0, len(subjects))
	for _, subject := range subjects {
		webhook := cfg.Webhooks[subject]
		if webhook == nil {
			webhook = &config.Webhook{}
		}
		webhooks = append(webhooks, OctobaWebhook{
			Subject: subject,
			Events:  cloneStrings(webhook.Events),
			Filters: convertWebhookFilters(webhook.Filters),
		})
	}
	return webhooks
}

func convertWebhookFilters(filters config.Filters) config.Filters {
	converted := config.Filters{
		Require: convertWebhookFilterEntries(filters.Require),
		Reject:  convertWebhookFilterEntries(filters.Reject),
	}
	return converted
}

func convertWebhookFilterEntries(entries []config.Filter) []config.Filter {
	if entries == nil {
		return nil
	}
	converted := make([]config.Filter, len(entries))
	for index, entry := range entries {
		converted[index] = config.Filter{
			Path:   entry.Path,
			Values: cloneStrings(entry.Values),
		}
	}
	return converted
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func convertTriggers(cfg *config.Config) []OctobaTrigger {
	patterns := make([]string, 0, len(cfg.Triggers))
	for pattern := range cfg.Triggers {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)

	triggers := make([]OctobaTrigger, 0, len(patterns))
	for _, pattern := range patterns {
		workflow := cfg.Triggers[pattern]
		if workflow == nil {
			continue
		}
		trigger := convertWorkflow(workflow)
		trigger.Subjects = convertSubjects(pattern, workflow.Subjects)
		triggers = append(triggers, trigger)
	}
	return triggers
}

func convertSchedules(cfg *config.Config) []OctobaSchedule {
	expressions := make([]string, 0, len(cfg.Schedule))
	for expression := range cfg.Schedule {
		expressions = append(expressions, expression)
	}
	sort.Strings(expressions)

	schedules := make([]OctobaSchedule, 0, len(expressions))
	for _, expression := range expressions {
		workflow := cfg.Schedule[expression]
		if workflow == nil {
			continue
		}
		schedule := convertWorkflow(workflow)
		schedule.Cron = expression
		schedules = append(schedules, schedule)
	}
	return schedules
}

func convertWorkflow(workflow *config.Workflow) OctobaWorkflow {
	return OctobaWorkflow{
		Name:       workflow.Name,
		Input:      convertInput(workflow.Input),
		Prompt:     workflow.Prompt,
		Command:    append([]string(nil), workflow.Command...),
		Args:       append([]string(nil), workflow.Args...),
		Image:      convertImage(workflow.Image),
		Model:      workflow.Model,
		DeadLetter: convertDeadLetter(workflow.DeadLetter),
		TTL:        workflow.TTL,
		Mutex:      convertMutex(workflow.Mutex),
		Out:        convertOutputs(workflow.Out),
		Secrets:    convertSecrets(workflow.Secrets),
	}
}

func convertInput(input *config.Input) *OctobaInput {
	if input == nil {
		return nil
	}
	copied := *input
	return &copied
}

func convertSchemas(schemas map[string]*config.Schema) map[string]map[string]any {
	if len(schemas) == 0 {
		return nil
	}

	converted := make(map[string]map[string]any, len(schemas))
	for name, document := range schemas {
		if document == nil || document.Document == nil {
			continue
		}
		converted[name] = copySchemaDocument(document.Document)
	}
	return converted
}

func copySchemaDocument(document map[string]any) map[string]any {
	copied := make(map[string]any, len(document))
	for keyword, value := range document {
		copied[keyword] = value
	}
	return copied
}

func convertSubjects(pattern string, subjects []string) []string {
	converted := make([]string, 0, len(subjects)+1)
	converted = append(converted, pattern)
	seen := map[string]struct{}{pattern: {}}
	for _, subject := range subjects {
		if _, ok := seen[subject]; ok {
			continue
		}
		seen[subject] = struct{}{}
		converted = append(converted, subject)
	}
	return converted
}

func convertImage(image *config.Image) *config.Image {
	if image == nil {
		return nil
	}
	copied := *image
	return &copied
}

func convertDeadLetter(deadLetter *config.DeadLetter) *config.DeadLetter {
	if deadLetter == nil {
		return nil
	}
	copied := *deadLetter
	return &copied
}

func convertSecrets(secrets []config.Secret) []config.Secret {
	if len(secrets) == 0 {
		return nil
	}
	return append([]config.Secret(nil), secrets...)
}

func convertGit(git config.Git) *config.Git {
	copied := git
	return &copied
}

func convertRepos(repos []config.Repo) []config.Repo {
	if len(repos) == 0 {
		return nil
	}
	return append([]config.Repo(nil), repos...)
}

func convertOutputs(outputs []config.Output) []config.Output {
	if len(outputs) == 0 {
		return nil
	}
	return append([]config.Output(nil), outputs...)
}

func convertMutex(mutex *string) string {
	if mutex == nil {
		return ""
	}
	return *mutex
}
