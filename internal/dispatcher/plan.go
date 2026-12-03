package dispatcher

import (
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
)

// Action is what a reconciliation plan does for one ConfigMap.
type Action string

const (
	// ActionEnsureConsumer creates a missing consumer for a ConfigMap.
	ActionEnsureConsumer Action = "ensure-consumer"
)

// ConsumerSpec is the consumer a plan creates.
type ConsumerSpec struct {
	Name          string
	Description   string
	Filters       []string
	StartSequence uint64
}

// Operation is one step in a reconciliation plan.
type Operation struct {
	Action    Action
	ConfigMap string
	Consumer  ConsumerSpec
}

// Failure is one ConfigMap the dispatcher could not reconcile.
type Failure struct {
	ConfigMap string
	Err       error
}

func (f Failure) Error() string {
	return fmt.Sprintf("%s: %v", f.ConfigMap, f.Err)
}

// Plan is the reconciliation work for one pass over the dispatcher ConfigMaps.
type Plan struct {
	Operations []Operation
	Failures   []Failure
}

// BuildPlan validates every dispatcher ConfigMap independently and returns the
// consumers that each one needs.
func BuildPlan(configMaps []*corev1.ConfigMap) *Plan {
	plan := &Plan{}
	sorted := append([]*corev1.ConfigMap(nil), configMaps...)
	sort.SliceStable(sorted, func(left, right int) bool {
		return configMapKey(sorted[left]) < configMapKey(sorted[right])
	})

	for _, configMap := range sorted {
		operation, err := buildOperation(configMap)
		if err != nil {
			plan.Failures = append(plan.Failures, Failure{
				ConfigMap: configMapKey(configMap),
				Err:       err,
			})
			continue
		}
		if operation != nil {
			plan.Operations = append(plan.Operations, *operation)
		}
	}
	return plan
}

func buildOperation(configMap *corev1.ConfigMap) (*Operation, error) {
	if configMap == nil {
		return nil, fmt.Errorf("dispatcher ConfigMap is nil")
	}
	if configMap.Labels[componentLabel] != DispatcherComponent {
		return nil, fmt.Errorf("%s: %q: want %q", configMap.Name, componentLabel, DispatcherComponent)
	}

	name, err := ConsumerName(configMap)
	if err != nil {
		return nil, err
	}
	description, err := consumerDescription(configMap)
	if err != nil {
		return nil, err
	}
	config, err := readConfig(configMap)
	if err != nil {
		return nil, err
	}

	filters := ReduceFilters(configPatterns(config))
	if len(filters) == 0 {
		return nil, nil
	}
	return &Operation{
		Action:    ActionEnsureConsumer,
		ConfigMap: configMapKey(configMap),
		Consumer: ConsumerSpec{
			Name:          name,
			Description:   description,
			Filters:       filters,
			StartSequence: earliestSequence(config),
		},
	}, nil
}

func configMapKey(configMap *corev1.ConfigMap) string {
	if configMap == nil {
		return ""
	}
	if configMap.Namespace == "" {
		return configMap.Name
	}
	return configMap.Namespace + "/" + configMap.Name
}
