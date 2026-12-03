package dispatcher

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/zon/octoba/internal/subjects"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
)

const (
	// ConsumerPrefix starts the durable name of every dispatcher consumer.
	ConsumerPrefix = "octoba-"
	// DispatcherComponent identifies a dispatcher ConfigMap.
	DispatcherComponent = "dispatcher"
	// DispatcherConfigMapKey holds the dispatcher settings in a ConfigMap.
	DispatcherConfigMapKey = "dispatcher.yaml"

	partOfLabel    = "app.kubernetes.io/part-of"
	instanceLabel  = "app.kubernetes.io/instance"
	componentLabel = "app.kubernetes.io/component"
)

// Config is the data a dispatcher reads from one dispatcher ConfigMap.
type Config struct {
	Epoch     string                    `yaml:"epoch"`
	Workflows map[string]WorkflowConfig `yaml:"workflows"`
}

// Workflow is one workflow in a dispatcher ConfigMap.
type WorkflowConfig struct {
	Namespace  string            `yaml:"namespace"`
	Patterns   map[string]uint64 `yaml:"patterns"`
	DeadLetter string            `yaml:"deadLetter,omitempty"`
}

// Triggers reports whether subject at sequence activates the workflow.
func (w WorkflowConfig) Triggers(subject string, sequence uint64) bool {
	return subjects.Triggers(w.Patterns, subject, sequence)
}

func readConfig(configMap *corev1.ConfigMap) (Config, error) {
	if configMap == nil {
		return Config{}, fmt.Errorf("dispatcher ConfigMap is nil")
	}

	data, ok := configMap.Data[DispatcherConfigMapKey]
	if !ok {
		return Config{}, fmt.Errorf("%s: missing key %q", configMap.Name, DispatcherConfigMapKey)
	}

	var config Config
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		return Config{}, fmt.Errorf("%s: parse %s: %w", configMap.Name, DispatcherConfigMapKey, err)
	}
	return config, nil
}

// ConsumerName returns the deterministic durable consumer name for a ConfigMap.
func ConsumerName(configMap *corev1.ConfigMap) (string, error) {
	identifier, configName, err := configIdentity(configMap)
	if err != nil {
		return "", err
	}
	return ConsumerPrefix + shortHash(identifier+"/"+configName), nil
}

func consumerDescription(configMap *corev1.ConfigMap) (string, error) {
	identifier, configName, err := configIdentity(configMap)
	if err != nil {
		return "", err
	}
	return identifier + "/" + configName, nil
}

func configIdentity(configMap *corev1.ConfigMap) (string, string, error) {
	if configMap == nil {
		return "", "", fmt.Errorf("dispatcher ConfigMap is nil")
	}

	identifier := strings.TrimSpace(configMap.Labels[partOfLabel])
	if identifier == "" {
		return "", "", fmt.Errorf("%s: missing label %q", configMap.Name, partOfLabel)
	}
	configName := strings.TrimSpace(configMap.Labels[instanceLabel])
	if configName == "" {
		return "", "", fmt.Errorf("%s: missing label %q", configMap.Name, instanceLabel)
	}
	return identifier, configName, nil
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:8]
}

// ReduceFilters returns each pattern once, dropping a pattern when a broader
// pattern covers it.
func ReduceFilters(patterns []string) []string {
	unique := make(map[string]struct{}, len(patterns))
	for _, pattern := range patterns {
		if pattern != "" {
			unique[pattern] = struct{}{}
		}
	}

	kept := make([]string, 0, len(unique))
	for pattern := range unique {
		if coveredByOther(pattern, unique) {
			continue
		}
		kept = append(kept, pattern)
	}
	sort.Strings(kept)
	return kept
}

func coveredByOther(pattern string, patterns map[string]struct{}) bool {
	for other := range patterns {
		if other == pattern {
			continue
		}
		if covers(other, pattern) && (!covers(pattern, other) || other < pattern) {
			return true
		}
	}
	return false
}

// validateFilters reports whether every filter is a valid pattern covered by at
// least one stream subject.
func validateFilters(filters, streamSubjects []string) error {
	for _, filter := range filters {
		if err := subjects.ValidatePattern(filter); err != nil {
			return err
		}
		if !coveredByStream(filter, streamSubjects) {
			return fmt.Errorf("filter %q is not covered by stream subjects %v", filter, streamSubjects)
		}
	}
	return nil
}

func coveredByStream(filter string, streamSubjects []string) bool {
	for _, streamSubject := range streamSubjects {
		if covers(streamSubject, filter) {
			return true
		}
	}
	return false
}

func covers(broader, narrower string) bool {
	if subjects.ValidatePattern(broader) != nil || subjects.ValidatePattern(narrower) != nil {
		return false
	}

	broad := strings.Split(broader, ".")
	narrow := strings.Split(narrower, ".")

	for index, token := range broad {
		if token == ">" {
			return len(narrow) > index
		}
		if index >= len(narrow) {
			return false
		}
		if narrow[index] == ">" {
			return false
		}
		if token == "*" {
			continue
		}
		if token != narrow[index] {
			return false
		}
	}
	return len(broad) == len(narrow)
}

func configPatterns(config Config) []string {
	patterns := make([]string, 0, len(config.Workflows))
	for _, workflow := range config.Workflows {
		for pattern := range workflow.Patterns {
			patterns = append(patterns, pattern)
		}
	}
	return patterns
}

func earliestSequence(config Config) uint64 {
	var earliest uint64
	for _, workflow := range config.Workflows {
		for _, sequence := range workflow.Patterns {
			if earliest == 0 || sequence < earliest {
				earliest = sequence
			}
		}
	}
	if earliest < 1 {
		return 1
	}
	return earliest
}
