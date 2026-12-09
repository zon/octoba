package apply

import (
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v4"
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

// ReadDispatcherState returns the stream-derived state recorded in a dispatcher ConfigMap.
func ReadDispatcherState(configMap *corev1.ConfigMap) (DispatcherState, error) {
	if configMap == nil {
		return DispatcherState{}, nil
	}

	data, ok := configMap.Data[DispatcherConfigMapKey]
	if !ok {
		return DispatcherState{}, fmt.Errorf("%s: missing key %q", configMap.Name, DispatcherConfigMapKey)
	}

	var rendered DispatcherConfig
	if err := yaml.Unmarshal([]byte(data), &rendered); err != nil {
		return DispatcherState{}, fmt.Errorf("%s: parse %s: %w", configMap.Name, DispatcherConfigMapKey, err)
	}

	sequences := make(subjects.Sequences, len(rendered.Workflows))
	for name, workflow := range rendered.Workflows {
		patterns := make(map[string]uint64, len(workflow.Patterns))
		for pattern, sequence := range workflow.Patterns {
			patterns[pattern] = sequence
		}
		sequences[name] = patterns
	}

	return DispatcherState{Epoch: rendered.Epoch, Sequences: sequences}, nil
}

// UpdateDispatcherState records the stream creation time and activation sequences.
// A different stream creation time resets every pattern to the next sequence.
func UpdateDispatcherState(previous DispatcherState, stream *nats.StreamInfo, cfg *config.Config) (DispatcherState, error) {
	if cfg == nil {
		return DispatcherState{}, fmt.Errorf("update dispatcher state: config is nil")
	}
	if stream == nil {
		return DispatcherState{}, fmt.Errorf("update dispatcher state: stream info is nil")
	}

	sequences := previous.Sequences
	if !SameStreamEpoch(previous.Epoch, stream.Created) {
		sequences = nil
	}

	workflows := make(map[string][]string, len(cfg.Workflows))
	for _, workflow := range sortedWorkflows(cfg) {
		workflows[workflow.Name] = workflow.Subjects
	}

	return DispatcherState{
		Epoch:     stream.Created.UTC().Format(time.RFC3339),
		Sequences: subjects.UpdateSequences(sequences, workflows, stream.State.LastSeq+1),
	}, nil
}

// SameStreamEpoch reports whether a recorded epoch matches a stream creation time.
func SameStreamEpoch(recorded string, created time.Time) bool {
	parsed, err := time.Parse(time.RFC3339, recorded)
	if err != nil {
		return false
	}
	return parsed.UTC().Format(time.RFC3339) == created.UTC().Format(time.RFC3339)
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
		"%s: dispatcher ConfigMap is %d bytes, larger than the %d byte limit; reduce the config size",
		file,
		size,
		maxDispatcherConfigMapBytes,
	)
}
