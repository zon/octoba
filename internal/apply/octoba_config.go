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
	OctobaNamespace string            `json:"octobaNamespace" yaml:"octobaNamespace"`
	Image           *OctobaImage      `json:"image,omitempty" yaml:"image,omitempty"`
	Model           string            `json:"model,omitempty" yaml:"model,omitempty"`
	DeadLetter      *OctobaDeadLetter `json:"deadLetter,omitempty" yaml:"deadLetter,omitempty"`
	OpenCodeSecret  string            `json:"openCodeSecret,omitempty" yaml:"openCodeSecret,omitempty"`
	Secrets         []OctobaSecret    `json:"secrets,omitempty" yaml:"secrets,omitempty"`
	Repos           []OctobaRepo      `json:"repos,omitempty" yaml:"repos,omitempty"`
	Workflows       []OctobaWorkflow  `json:"workflows" yaml:"workflows"`
}

// OctobaWorkflow is one resolved workflow in an OctobaConfig.
type OctobaWorkflow struct {
	Name       string            `json:"name" yaml:"name"`
	Subjects   []string          `json:"subjects" yaml:"subjects"`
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

// OctobaImage configures the container image a workflow uses.
type OctobaImage = config.Image

// OctobaDeadLetter configures where a workflow publishes a message it cannot process.
type OctobaDeadLetter = config.DeadLetter

// OctobaSecret is one Kubernetes Secret mount for a workflow.
type OctobaSecret = config.Secret

// OctobaRepo is one Git repository the work step clones.
type OctobaRepo = config.Repo

// OctobaOutput is one workflow output.
type OctobaOutput = config.Output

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
	if err := cfg.ResolveNames(identity.Identifier); err != nil {
		return nil, err
	}

	secret := ""
	if len(openCodeSecret) > 0 {
		secret = openCodeSecret[0]
	} else if configHasModel(cfg) {
		secret = RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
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
			Model:           cfg.Model,
			DeadLetter:      convertDeadLetter(cfg.DeadLetter),
			OpenCodeSecret:  secret,
			Secrets:         convertSecrets(cfg.Secrets),
			Repos:           convertRepos(cfg.Repos),
			Workflows:       convertWorkflows(cfg),
		},
	}, nil
}

// ConvertConfigSet converts every loaded repository config to an OctobaConfig.
func ConvertConfigSet(set *config.Set, identity repository.Identity) ([]*OctobaConfig, error) {
	if set == nil {
		return nil, fmt.Errorf("convert OctobaConfig set: config set is nil")
	}

	converted := make([]*OctobaConfig, 0, len(set.Configs))
	for _, cfg := range set.Configs {
		resource, err := ConvertConfig(cfg, identity)
		if err != nil {
			return nil, err
		}
		converted = append(converted, resource)
	}
	return converted, nil
}

func configHasModel(cfg *config.Config) bool {
	if cfg.Model != "" {
		return true
	}
	for _, workflow := range cfg.Triggers {
		if workflow != nil && (workflow.Model != "" || workflow.EffectiveModel != "") {
			return true
		}
	}
	return false
}

func convertWorkflows(cfg *config.Config) []OctobaWorkflow {
	patterns := make([]string, 0, len(cfg.Triggers))
	for pattern := range cfg.Triggers {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)

	workflows := make([]OctobaWorkflow, 0, len(patterns))
	for _, pattern := range patterns {
		workflow := cfg.Triggers[pattern]
		if workflow == nil {
			continue
		}
		workflows = append(workflows, OctobaWorkflow{
			Name:       workflow.Name,
			Subjects:   convertSubjects(pattern, workflow.Subjects),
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
		})
	}
	return workflows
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
