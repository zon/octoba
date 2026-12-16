package dispatcher

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/subjects"
	corev1 "k8s.io/api/core/v1"
)

// Action is what a reconciliation plan does for one ConfigMap.
type Action string

const (
	// ActionEnsureConsumer creates a missing consumer for a ConfigMap.
	ActionEnsureConsumer Action = "ensure-consumer"
	// ActionDeleteConsumer removes a consumer that is being replaced or orphaned.
	ActionDeleteConsumer Action = "delete-consumer"
	// ActionWriteState creates or updates a dispatcher state ConfigMap.
	ActionWriteState Action = "write-state"
	// ActionDeleteState removes an orphaned dispatcher state ConfigMap.
	ActionDeleteState Action = "delete-state"
)

// CleanupInput is the set of live consumers and state ConfigMaps found before
// reconciliation, along with the dispatcher ConfigMaps that still exist.
type CleanupInput struct {
	ConfigMaps []*corev1.ConfigMap
	States     []*corev1.ConfigMap
	Consumers  []string
}

// ConsumerSpec is the consumer a plan creates.
type ConsumerSpec struct {
	Name          string
	Description   string
	Filters       []string
	StartSequence uint64
}

// Operation is one step in a reconciliation plan.
type Operation struct {
	Action         Action
	ConfigMap      string
	Consumer       ConsumerSpec
	StateConfigMap *corev1.ConfigMap
	CreateState    bool
	Replace        bool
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

// StartupInput is one dispatcher ConfigMap with the state and consumer found
// for it before reconciliation.
type StartupInput struct {
	ConfigMap   *corev1.ConfigMap
	State       *corev1.ConfigMap
	StateErr    error
	Consumer    *nats.ConsumerInfo
	ConsumerErr error
}

// BuildPlan validates every dispatcher ConfigMap independently and returns the
// consumers that each one needs without considering saved state.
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

// BuildStartupPlan reconciles each dispatcher ConfigMap with its state and
// consumer. A config file's failure does not stop the others.
func BuildStartupPlan(inputs []StartupInput) *Plan {
	plan := &Plan{}
	sorted := append([]StartupInput(nil), inputs...)
	sort.SliceStable(sorted, func(left, right int) bool {
		return configMapKey(sorted[left].ConfigMap) < configMapKey(sorted[right].ConfigMap)
	})

	for _, input := range sorted {
		operations, err := buildStartupOperations(input)
		if err != nil {
			plan.Failures = append(plan.Failures, Failure{
				ConfigMap: configMapKey(input.ConfigMap),
				Err:       err,
			})
			continue
		}
		plan.Operations = append(plan.Operations, operations...)
	}
	return plan
}

// BuildCleanupPlan removes consumers and state ConfigMaps that no longer have
// a dispatcher ConfigMap.
func BuildCleanupPlan(input CleanupInput) *Plan {
	expectedConsumers, expectedStates, failures := expectedResources(input.ConfigMaps)
	plan := &Plan{Failures: failures}
	// Keep all resources while a dispatcher ConfigMap cannot be identified.
	if len(failures) > 0 {
		return plan
	}

	consumers := append([]string(nil), input.Consumers...)
	sort.Strings(consumers)
	for _, name := range consumers {
		if !strings.HasPrefix(name, ConsumerPrefix) {
			continue
		}
		if _, ok := expectedConsumers[name]; ok {
			continue
		}
		plan.Operations = append(plan.Operations, Operation{
			Action:    ActionDeleteConsumer,
			ConfigMap: name,
			Consumer:  ConsumerSpec{Name: name},
		})
	}

	states := append([]*corev1.ConfigMap(nil), input.States...)
	sort.SliceStable(states, func(left, right int) bool {
		return configMapKey(states[left]) < configMapKey(states[right])
	})
	for _, state := range states {
		if state == nil || state.Labels[componentLabel] != StateComponent {
			continue
		}
		if _, ok := expectedStates[configMapKey(state)]; ok {
			continue
		}
		plan.Operations = append(plan.Operations, Operation{
			Action:         ActionDeleteState,
			ConfigMap:      configMapKey(state),
			StateConfigMap: state,
		})
	}
	return plan
}

func expectedResources(configMaps []*corev1.ConfigMap) (map[string]struct{}, map[string]struct{}, []Failure) {
	consumers := make(map[string]struct{}, len(configMaps))
	states := make(map[string]struct{}, len(configMaps))
	var failures []Failure
	for _, configMap := range configMaps {
		name, err := ConsumerName(configMap)
		if err != nil {
			failures = append(failures, Failure{
				ConfigMap: configMapKey(configMap),
				Err:       err,
			})
			continue
		}
		config, err := readConfig(configMap)
		if err == nil && len(ReduceFilters(configPatterns(config))) == 0 {
			continue
		}
		consumers[name] = struct{}{}
		stateName := name + stateConfigMapSuffix
		if configMap.Namespace != "" {
			stateName = configMap.Namespace + "/" + stateName
		}
		states[stateName] = struct{}{}
	}
	return consumers, states, failures
}

func buildStartupOperations(input StartupInput) ([]Operation, error) {
	configMap := input.ConfigMap
	if configMap == nil {
		return nil, fmt.Errorf("dispatcher ConfigMap is nil")
	}
	if configMap.Labels[componentLabel] != DispatcherComponent {
		return nil, fmt.Errorf("%s: %q: want %q", configMap.Name, componentLabel, DispatcherComponent)
	}
	if input.StateErr != nil {
		return nil, input.StateErr
	}
	if input.ConsumerErr != nil {
		return nil, input.ConsumerErr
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
	spec := ConsumerSpec{Name: name, Description: description, Filters: filters}
	key := configMapKey(configMap)

	if input.State == nil {
		return missingStateOperations(input, config, spec, key)
	}

	state, err := ReadStateConfigMap(input.State)
	if err != nil {
		return nil, err
	}
	if StateMatchesConfig(state, config) {
		if input.Consumer == nil {
			spec.StartSequence = atLeastOne(state.Resume)
			return []Operation{{Action: ActionEnsureConsumer, ConfigMap: key, Consumer: spec}}, nil
		}
		if consumerFiltersMatch(input.Consumer, state) {
			return nil, nil
		}
		start := atLeastOne(state.Resume)
		return replaceOperations(input, config, spec, start)
	}

	oldPosition := state.Resume
	if input.Consumer != nil {
		oldPosition = ConsumerPosition(input.Consumer)
	}
	start := StartSequence(oldPosition, state, config)
	return replaceOperations(input, config, spec, start)
}

func missingStateOperations(
	input StartupInput,
	config Config,
	spec ConsumerSpec,
	key string,
) ([]Operation, error) {
	state := StateFromConfig(config)
	if input.Consumer != nil {
		if position := ConsumerPosition(input.Consumer); position > 0 {
			state.Resume = position
		}
		operation, err := writeStateOperation(input.ConfigMap, state, nil, true)
		if err != nil {
			return nil, err
		}
		return []Operation{operation}, nil
	}

	spec.StartSequence = atLeastOne(state.Resume)
	operation, err := writeStateOperation(input.ConfigMap, state, nil, true)
	if err != nil {
		return nil, err
	}
	return []Operation{
		operation,
		{Action: ActionEnsureConsumer, ConfigMap: key, Consumer: spec},
	}, nil
}

func replaceOperations(
	input StartupInput,
	config Config,
	spec ConsumerSpec,
	start uint64,
) ([]Operation, error) {
	state := StateFromConfig(config)
	state.Resume = start
	spec.StartSequence = start
	key := configMapKey(input.ConfigMap)

	operation, err := writeStateOperation(input.ConfigMap, state, input.State, false)
	if err != nil {
		return nil, err
	}
	operations := make([]Operation, 0, 3)
	if input.Consumer != nil {
		operations = append(operations, Operation{
			Action:    ActionDeleteConsumer,
			ConfigMap: key,
			Consumer:  ConsumerSpec{Name: spec.Name},
		})
	}
	operations = append(operations,
		Operation{Action: ActionEnsureConsumer, ConfigMap: key, Consumer: spec, Replace: true},
		operation,
	)
	return operations, nil
}

func writeStateOperation(
	configMap *corev1.ConfigMap,
	state State,
	existing *corev1.ConfigMap,
	create bool,
) (Operation, error) {
	rendered, err := RenderStateConfigMap(configMap, state)
	if err != nil {
		return Operation{}, err
	}
	if existing != nil {
		rendered.ResourceVersion = existing.ResourceVersion
	}
	return Operation{
		Action:         ActionWriteState,
		ConfigMap:      configMapKey(configMap),
		StateConfigMap: rendered,
		CreateState:    create,
	}, nil
}

// StateFromConfig builds the initial state recorded for a dispatcher ConfigMap.
func StateFromConfig(config Config) State {
	workflows := make(subjects.Sequences, len(config.Workflows))
	for name, workflow := range config.Workflows {
		patterns := make(map[string]uint64, len(workflow.Patterns))
		for pattern, activation := range workflow.Patterns {
			patterns[pattern] = activation
		}
		workflows[name] = patterns
	}
	return State{
		Epoch:     config.Epoch,
		Resume:    earliestSequence(config),
		Workflows: workflows,
	}
}

func consumerFiltersMatch(info *nats.ConsumerInfo, state State) bool {
	if info == nil {
		return false
	}
	wanted := ReduceFilters(stateConfigPatterns(state))
	return sameStrings(wanted, info.Config.FilterSubjects)
}

func stateConfigPatterns(state State) []string {
	patterns := make([]string, 0, len(state.Workflows))
	for _, workflow := range state.Workflows {
		for pattern := range workflow {
			patterns = append(patterns, pattern)
		}
	}
	return patterns
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy := append([]string(nil), left...)
	rightCopy := append([]string(nil), right...)
	sort.Strings(leftCopy)
	sort.Strings(rightCopy)
	for i := range leftCopy {
		if leftCopy[i] != rightCopy[i] {
			return false
		}
	}
	return true
}

func atLeastOne(sequence uint64) uint64 {
	if sequence < 1 {
		return 1
	}
	return sequence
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
