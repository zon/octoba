package dispatcher

import (
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// StateComponent marks a dispatcher state ConfigMap.
	StateComponent = "dispatcher-state"
	// StateConfigMapKey holds the dispatcher state in a state ConfigMap.
	StateConfigMapKey = "state.yaml"

	stateConfigMapSuffix = "-state"
	managedByLabel       = "app.kubernetes.io/managed-by"
	managedByValue       = "Octoba"
	repositoryAnnotation = "octoba.io/repo"
)

// State is the applied dispatcher state for one dispatcher ConfigMap.
type State struct {
	Epoch     string             `yaml:"epoch"`
	Resume    uint64             `yaml:"resume"`
	Workflows subjects.Sequences `yaml:"workflows,omitempty"`
}

// StateConfigMapName returns the state ConfigMap name for a dispatcher ConfigMap.
func StateConfigMapName(configMap *corev1.ConfigMap) (string, error) {
	name, err := ConsumerName(configMap)
	if err != nil {
		return "", err
	}
	return name + stateConfigMapSuffix, nil
}

// RenderStateConfigMap renders the state ConfigMap for a dispatcher ConfigMap.
func RenderStateConfigMap(configMap *corev1.ConfigMap, state State) (*corev1.ConfigMap, error) {
	name, err := StateConfigMapName(configMap)
	if err != nil {
		return nil, err
	}
	_, configName, err := configIdentity(configMap)
	if err != nil {
		return nil, err
	}
	repository := strings.TrimSpace(configMap.Annotations[repositoryAnnotation])
	if repository == "" {
		return nil, fmt.Errorf("%s: missing annotation %q", configMap.Name, repositoryAnnotation)
	}

	data, err := yaml.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal state ConfigMap: %w", name, err)
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: configMap.Namespace,
			Labels: map[string]string{
				managedByLabel: managedByValue,
				instanceLabel:  configName,
				componentLabel: StateComponent,
			},
			Annotations: map[string]string{repositoryAnnotation: repository},
		},
		Data: map[string]string{StateConfigMapKey: string(data)},
	}, nil
}

// ReadStateConfigMap reads the state from a dispatcher state ConfigMap.
func ReadStateConfigMap(configMap *corev1.ConfigMap) (State, error) {
	if configMap == nil {
		return State{}, fmt.Errorf("state ConfigMap is nil")
	}

	data, ok := configMap.Data[StateConfigMapKey]
	if !ok {
		return State{}, fmt.Errorf("%s: missing key %q", configMap.Name, StateConfigMapKey)
	}

	var state State
	if err := yaml.Unmarshal([]byte(data), &state); err != nil {
		return State{}, fmt.Errorf("%s: parse %s: %w", configMap.Name, StateConfigMapKey, err)
	}
	return state, nil
}

// StateMatchesConfig reports whether the state records the same epoch and
// workflow patterns as the dispatcher ConfigMap.
func StateMatchesConfig(state State, config Config) bool {
	if state.Epoch != config.Epoch || len(state.Workflows) != len(config.Workflows) {
		return false
	}

	for name, workflow := range config.Workflows {
		patterns, ok := state.Workflows[name]
		if !ok || len(patterns) != len(workflow.Patterns) {
			return false
		}
		for pattern, activation := range workflow.Patterns {
			recorded, ok := patterns[pattern]
			if !ok || recorded != activation {
				return false
			}
		}
	}
	return true
}

// StreamEpochMatches reports whether the live stream creation time matches the
// epoch recorded in a dispatcher ConfigMap. An absent epoch or creation time is
// treated as a match, because there is nothing to compare.
func StreamEpochMatches(recorded string, created time.Time) bool {
	if recorded == "" || created.IsZero() {
		return true
	}
	parsed, err := time.Parse(time.RFC3339, recorded)
	if err != nil {
		return false
	}
	return parsed.UTC().Format(time.RFC3339) == created.UTC().Format(time.RFC3339)
}

func sameStreamEpoch(recorded string, created time.Time) bool {
	return StreamEpochMatches(recorded, created)
}

// ConsumerPosition returns the next stream sequence after the consumer's
// acknowledgment floor, or its start sequence when it has no acknowledgment.
func ConsumerPosition(info *nats.ConsumerInfo) uint64 {
	if info == nil {
		return 0
	}
	if info.AckFloor.Stream == 0 {
		return info.Config.OptStartSeq
	}
	return info.AckFloor.Stream + 1
}

// StartSequence returns the sequence a replacement consumer starts at. It is
// the lower of the old position and the earliest added or changed activation.
func StartSequence(oldPosition uint64, state State, config Config) uint64 {
	start := oldPosition
	if earliest, ok := earliestChangedActivation(state, config); ok && (start == 0 || earliest < start) {
		start = earliest
	}
	if start < 1 {
		return 1
	}
	return start
}

func earliestChangedActivation(state State, config Config) (uint64, bool) {
	changed := false
	epochChanged := state.Epoch != config.Epoch
	var earliest uint64

	for name, workflow := range config.Workflows {
		previous := state.Workflows[name]
		for pattern, activation := range workflow.Patterns {
			recorded, ok := previous[pattern]
			if !epochChanged && ok && recorded == activation {
				continue
			}
			if !changed || activation < earliest {
				earliest = activation
				changed = true
			}
		}
	}
	return earliest, changed
}
