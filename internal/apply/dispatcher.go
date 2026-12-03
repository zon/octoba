package apply

import (
	"fmt"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// DispatcherComponent marks a dispatcher ConfigMap.
	DispatcherComponent = "dispatcher"
	// DispatcherConfigMapKey holds the dispatcher settings in a dispatcher ConfigMap.
	DispatcherConfigMapKey = "dispatcher.yaml"

	// maxDispatcherConfigMapBytes is the Kubernetes ConfigMap size limit.
	maxDispatcherConfigMapBytes = 1 << 20

	dispatcherPurpose = "dispatcher"
)

// DispatcherConfig is the data a dispatcher reads from its ConfigMap.
type DispatcherConfig struct {
	Epoch     string                        `yaml:"epoch"`
	Workflows map[string]DispatcherWorkflow `yaml:"workflows"`
}

// DispatcherWorkflow is one workflow in a dispatcher ConfigMap.
type DispatcherWorkflow struct {
	Namespace  string            `yaml:"namespace"`
	Patterns   map[string]uint64 `yaml:"patterns"`
	DeadLetter string            `yaml:"deadLetter,omitempty"`
}

// DispatcherState is the stream-derived state a dispatcher ConfigMap records.
type DispatcherState struct {
	Epoch     string
	Sequences subjects.Sequences
}

// RenderDispatcherConfigMap renders the dispatcher ConfigMap for one config file.
func RenderDispatcherConfigMap(cfg *config.Config, identity repository.Identity, state DispatcherState) (*corev1.ConfigMap, error) {
	if cfg == nil {
		return nil, fmt.Errorf("render dispatcher ConfigMap: config is nil")
	}

	rendered := DispatcherConfig{
		Epoch:     state.Epoch,
		Workflows: make(map[string]DispatcherWorkflow, len(cfg.Workflows)),
	}
	for _, workflow := range sortedWorkflows(cfg) {
		patterns := make(map[string]uint64, len(workflow.Subjects))
		for _, pattern := range workflow.Subjects {
			patterns[pattern] = state.Sequences[workflow.Name][pattern]
		}
		rendered.Workflows[workflow.Name] = DispatcherWorkflow{
			Namespace:  cfg.Namespace,
			Patterns:   patterns,
			DeadLetter: deadLetterSubject(workflow.DeadLetter),
		}
	}

	data, err := yaml.Marshal(rendered)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal dispatcher ConfigMap: %w", cfg.File, err)
	}
	if len(data) > maxDispatcherConfigMapBytes {
		return nil, dispatcherSizeError(cfg.File, len(data))
	}

	labels := ResourceLabels(identity, cfg.Name)
	labels[ComponentLabel] = DispatcherComponent

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RenderDispatcherConfigMapName(identity.Identifier, cfg.Name),
			Namespace:   cfg.OctobaNamespace,
			Labels:      labels,
			Annotations: ResourceAnnotations(identity),
		},
		Data: map[string]string{DispatcherConfigMapKey: string(data)},
	}, nil
}

// RenderDispatcherConfigMapName is the deterministic dispatcher ConfigMap name for a config file.
func RenderDispatcherConfigMapName(identifier, configName string) string {
	return repositoryResourceName(identifier, configName, dispatcherPurpose)
}

func deadLetterSubject(deadLetter *config.DeadLetter) string {
	if deadLetter == nil {
		return ""
	}
	return deadLetter.Subject
}

func dispatcherSizeError(file string, size int) error {
	return fmt.Errorf(
		"%s: dispatcher ConfigMap is %d bytes, larger than the %d byte limit; split it into multiple .octoba/*.yaml files",
		file,
		size,
		maxDispatcherConfigMapBytes,
	)
}
