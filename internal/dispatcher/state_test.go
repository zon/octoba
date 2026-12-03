package dispatcher

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/subjects"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRenderStateConfigMap(t *testing.T) {
	configMap := stateTestConfigMap("orders-dispatcher", `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.shipped: 101
`)
	state := State{
		Epoch:  "2026-12-02T12:00:00Z",
		Resume: 42,
		Workflows: subjects.Sequences{
			"orders-created": {
				"orders.created": 40,
				"orders.shipped": 101,
			},
		},
	}

	rendered, err := RenderStateConfigMap(configMap, state)
	if err != nil {
		t.Fatalf("RenderStateConfigMap() error = %v", err)
	}

	wantName := ConsumerNameMust(t, configMap) + stateConfigMapSuffix
	if rendered.Name != wantName {
		t.Errorf("name = %q, want %q", rendered.Name, wantName)
	}
	if rendered.Namespace != configMap.Namespace {
		t.Errorf("namespace = %q, want %q", rendered.Namespace, configMap.Namespace)
	}
	if got := rendered.Labels[managedByLabel]; got != managedByValue {
		t.Errorf("managed-by = %q, want %q", got, managedByValue)
	}
	if got := rendered.Labels[componentLabel]; got != StateComponent {
		t.Errorf("component = %q, want %q", got, StateComponent)
	}
	if got := rendered.Labels[instanceLabel]; got != configMap.Labels[instanceLabel] {
		t.Errorf("instance = %q, want %q", got, configMap.Labels[instanceLabel])
	}
	if _, ok := rendered.Labels[partOfLabel]; ok {
		t.Error("state ConfigMap has the part-of label, want none")
	}
	if got := rendered.Annotations[repositoryAnnotation]; got != configMap.Annotations[repositoryAnnotation] {
		t.Errorf("repository annotation = %q, want %q", got, configMap.Annotations[repositoryAnnotation])
	}

	got, err := ReadStateConfigMap(rendered)
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if !reflect.DeepEqual(got, state) {
		t.Errorf("ReadStateConfigMap() = %+v, want %+v", got, state)
	}
}

func TestRenderStateConfigMapErrors(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		want      string
	}{
		{
			name:      "nil ConfigMap",
			configMap: nil,
			want:      "nil",
		},
		{
			name: "missing repository annotation",
			configMap: func() *corev1.ConfigMap {
				configMap := stateTestConfigMap("orders", "workflows: {}")
				delete(configMap.Annotations, repositoryAnnotation)
				return configMap
			}(),
			want: repositoryAnnotation,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := RenderStateConfigMap(tt.configMap, State{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RenderStateConfigMap() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestReadStateConfigMapErrors(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		want      string
	}{
		{
			name:      "nil ConfigMap",
			configMap: nil,
			want:      "nil",
		},
		{
			name: "missing key",
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "orders-state"},
			},
			want: StateConfigMapKey,
		},
		{
			name: "invalid YAML",
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "orders-state"},
				Data:       map[string]string{StateConfigMapKey: "["},
			},
			want: "parse",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadStateConfigMap(tt.configMap)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ReadStateConfigMap() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestStateMatchesConfig(t *testing.T) {
	config := Config{
		Epoch: "2026-12-02T12:00:00Z",
		Workflows: map[string]WorkflowConfig{
			"orders-created": {
				Patterns: map[string]uint64{
					"orders.created": 40,
					"orders.shipped": 101,
				},
			},
			"billing-created": {
				Patterns: map[string]uint64{"billing.created": 7},
			},
		},
	}
	state := State{
		Epoch: config.Epoch,
		Workflows: subjects.Sequences{
			"orders-created": {
				"orders.created": 40,
				"orders.shipped": 101,
			},
			"billing-created": {"billing.created": 7},
		},
	}

	tests := []struct {
		name   string
		state  State
		config Config
		want   bool
	}{
		{
			name:   "matching",
			state:  state,
			config: config,
			want:   true,
		},
		{
			name: "epoch differs",
			state: func() State {
				changed := copyState(state)
				changed.Epoch = "2026-12-01T12:00:00Z"
				return changed
			}(),
			config: config,
		},
		{
			name: "workflow added",
			state: func() State {
				changed := copyState(state)
				delete(changed.Workflows, "billing-created")
				return changed
			}(),
			config: config,
		},
		{
			name: "workflow name changed",
			state: func() State {
				changed := copyState(state)
				changed.Workflows["orders-created-v2"] = changed.Workflows["orders-created"]
				delete(changed.Workflows, "orders-created")
				return changed
			}(),
			config: config,
		},
		{
			name: "pattern added",
			state: func() State {
				changed := copyState(state)
				changed.Workflows["orders-created"]["orders.refunded"] = 120
				return changed
			}(),
			config: config,
		},
		{
			name: "activation changed",
			state: func() State {
				changed := copyState(state)
				changed.Workflows["orders-created"]["orders.shipped"] = 120
				return changed
			}(),
			config: config,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StateMatchesConfig(tt.state, tt.config); got != tt.want {
				t.Errorf("StateMatchesConfig() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStreamEpochMatches(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		recorded string
		created  time.Time
		want     bool
	}{
		{
			name:     "matching UTC time",
			recorded: "2026-12-02T12:00:00Z",
			created:  created,
			want:     true,
		},
		{
			name:     "different creation time",
			recorded: "2026-12-01T12:00:00Z",
			created:  created,
		},
		{
			name:     "empty epoch has nothing to compare",
			recorded: "",
			created:  created,
			want:     true,
		},
		{
			name:     "missing stream creation time has nothing to compare",
			recorded: "2026-12-01T12:00:00Z",
			want:     true,
		},
		{
			name:     "invalid epoch",
			recorded: "not a time",
			created:  created,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StreamEpochMatches(tt.recorded, tt.created); got != tt.want {
				t.Errorf("StreamEpochMatches(%q, %s) = %v, want %v", tt.recorded, tt.created, got, tt.want)
			}
		})
	}
}

func TestConsumerPosition(t *testing.T) {
	tests := []struct {
		name string
		info *nats.ConsumerInfo
		want uint64
	}{
		{
			name: "ack floor advances to the next sequence",
			info: &nats.ConsumerInfo{AckFloor: nats.SequenceInfo{Stream: 99}},
			want: 100,
		},
		{
			name: "no ack uses the start sequence",
			info: &nats.ConsumerInfo{
				AckFloor: nats.SequenceInfo{Stream: 0},
				Config:   nats.ConsumerConfig{OptStartSeq: 42},
			},
			want: 42,
		},
		{
			name: "no ack and no start sequence",
			info: &nats.ConsumerInfo{},
			want: 0,
		},
		{
			name: "nil consumer",
			info: nil,
			want: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ConsumerPosition(tt.info); got != tt.want {
				t.Errorf("ConsumerPosition() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestStartSequence(t *testing.T) {
	config := Config{
		Epoch: "2026-12-02T12:00:00Z",
		Workflows: map[string]WorkflowConfig{
			"orders-created": {
				Patterns: map[string]uint64{"orders.created": 40},
			},
			"orders-shipped": {
				Patterns: map[string]uint64{"orders.shipped": 101},
			},
		},
	}

	tests := []struct {
		name        string
		oldPosition uint64
		state       State
		config      Config
		want        uint64
	}{
		{
			name:        "unchanged backlog keeps the old position",
			oldPosition: 100,
			state: State{
				Epoch: config.Epoch,
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
					"orders-shipped": {"orders.shipped": 101},
				},
			},
			config: config,
			want:   100,
		},
		{
			name:        "changed pattern starts at its activation",
			oldPosition: 100,
			state: State{
				Epoch: config.Epoch,
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
				},
			},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{"orders.created": 60},
					},
				},
			},
			want: 60,
		},
		{
			name:        "added pattern starts at its activation",
			oldPosition: 100,
			state: State{
				Epoch: config.Epoch,
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
				},
			},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{
							"orders.created":  40,
							"orders.refunded": 55,
						},
					},
				},
			},
			want: 55,
		},
		{
			name:        "added workflow starts at its earliest activation",
			oldPosition: 100,
			state: State{
				Epoch: config.Epoch,
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
				},
			},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{"orders.created": 40},
					},
					"orders-shipped": {
						Patterns: map[string]uint64{
							"orders.shipped": 70,
							"orders.sent":    80,
						},
					},
				},
			},
			want: 70,
		},
		{
			name:        "removed workflow keeps the old position",
			oldPosition: 100,
			state: State{
				Epoch: config.Epoch,
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
					"orders-shipped": {"orders.shipped": 101},
				},
			},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{"orders.created": 40},
					},
				},
			},
			want: 100,
		},
		{
			name:        "changed epoch treats every pattern as changed",
			oldPosition: 100,
			state: State{
				Epoch: "2026-12-01T12:00:00Z",
				Workflows: subjects.Sequences{
					"orders-created": {"orders.created": 40},
				},
			},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{"orders.created": 40},
					},
				},
			},
			want: 40,
		},
		{
			name:        "start sequence is at least one",
			oldPosition: 0,
			state: State{
				Epoch:     config.Epoch,
				Workflows: subjects.Sequences{},
			},
			config: Config{
				Epoch:     config.Epoch,
				Workflows: map[string]WorkflowConfig{},
			},
			want: 1,
		},
		{
			name:        "zero activation clamps to one",
			oldPosition: 100,
			state:       State{Epoch: config.Epoch},
			config: Config{
				Epoch: config.Epoch,
				Workflows: map[string]WorkflowConfig{
					"orders-created": {
						Patterns: map[string]uint64{"orders.created": 0},
					},
				},
			},
			want: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StartSequence(tt.oldPosition, tt.state, tt.config); got != tt.want {
				t.Errorf("StartSequence() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestWorkflowTriggersOnlyAtOrAfterActivation(t *testing.T) {
	workflow := WorkflowConfig{
		Patterns: map[string]uint64{
			"orders.created": 100,
			"orders.shipped": 50,
		},
	}

	tests := []struct {
		name     string
		subject  string
		sequence uint64
		want     bool
	}{
		{
			name:     "old message below activation",
			subject:  "orders.created",
			sequence: 99,
		},
		{
			name:     "message at activation",
			subject:  "orders.created",
			sequence: 100,
			want:     true,
		},
		{
			name:     "message after activation",
			subject:  "orders.created",
			sequence: 101,
			want:     true,
		},
		{
			name:     "different subject",
			subject:  "orders.refunded",
			sequence: 101,
		},
		{
			name:     "another pattern is already active",
			subject:  "orders.shipped",
			sequence: 60,
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := workflow.Triggers(tt.subject, tt.sequence); got != tt.want {
				t.Errorf("Triggers(%q, %d) = %v, want %v", tt.subject, tt.sequence, got, tt.want)
			}
		})
	}
}

func stateTestConfigMap(name, data string) *corev1.ConfigMap {
	configMap := testConfigMap("octoba", name, data)
	configMap.Annotations = map[string]string{repositoryAnnotation: "github.com/zon/orders"}
	return configMap
}

func copyState(state State) State {
	copied := State{
		Epoch:     state.Epoch,
		Resume:    state.Resume,
		Workflows: make(subjects.Sequences, len(state.Workflows)),
	}
	for name, patterns := range state.Workflows {
		copied.Workflows[name] = make(map[string]uint64, len(patterns))
		for pattern, activation := range patterns {
			copied.Workflows[name][pattern] = activation
		}
	}
	return copied
}
