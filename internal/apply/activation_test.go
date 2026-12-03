package apply

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/subjects"
	corev1 "k8s.io/api/core/v1"
)

func TestUpdateDispatcherStateFirstApplyRecordsStreamEpoch(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
`)

	state, err := UpdateDispatcherState(DispatcherState{}, streamInfo("2026-12-02T12:00:00Z", 100), cfg)
	if err != nil {
		t.Fatalf("UpdateDispatcherState() error = %v", err)
	}

	if state.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want 2026-12-02T12:00:00Z", state.Epoch)
	}
	name := cfg.Workflows["orders.created"].Name
	if got := state.Sequences[name]["orders.created"]; got != 101 {
		t.Errorf("orders.created activation = %d, want 101", got)
	}
}

func TestUpdateDispatcherStateKeepsUnchangedSequences(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
  orders.shipped:
    command: [ship]
  orders.refunded:
    command: [refund]
`)

	created := cfg.Workflows["orders.created"].Name
	shipped := cfg.Workflows["orders.shipped"].Name
	refunded := cfg.Workflows["orders.refunded"].Name
	state, err := UpdateDispatcherState(DispatcherState{
		Epoch: "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{
			created: {"orders.created": 40},
			shipped: {"orders.shipped": 101},
		},
	}, streamInfo("2026-12-02T12:00:00Z", 149), cfg)
	if err != nil {
		t.Fatalf("UpdateDispatcherState() error = %v", err)
	}

	if got := state.Sequences[created]["orders.created"]; got != 40 {
		t.Errorf("unchanged orders.created activation = %d, want 40", got)
	}
	if got := state.Sequences[shipped]["orders.shipped"]; got != 101 {
		t.Errorf("unchanged orders.shipped activation = %d, want 101", got)
	}
	if got := state.Sequences[refunded]["orders.refunded"]; got != 150 {
		t.Errorf("new orders.refunded activation = %d, want 150", got)
	}
}

func TestUpdateDispatcherStateChangedPatternStartsAtNextSequence(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    name: orders-created
    command: [run]
`)

	state, err := UpdateDispatcherState(DispatcherState{
		Epoch: "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{
			cfg.Workflows["orders.created"].Name: {"orders.old": 101},
		},
	}, streamInfo("2026-12-02T12:00:00Z", 149), cfg)
	if err != nil {
		t.Fatalf("UpdateDispatcherState() error = %v", err)
	}

	patterns := state.Sequences[cfg.Workflows["orders.created"].Name]
	if got := patterns["orders.created"]; got != 150 {
		t.Errorf("changed orders.created activation = %d, want 150", got)
	}
	if _, ok := patterns["orders.old"]; ok {
		t.Errorf("old pattern still active: %v", patterns)
	}
}

func TestUpdateDispatcherStateResetsOnStreamEpochChange(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
  orders.shipped:
    command: [ship]
`)

	created := cfg.Workflows["orders.created"].Name
	shipped := cfg.Workflows["orders.shipped"].Name
	state, err := UpdateDispatcherState(DispatcherState{
		Epoch: "2026-12-01T09:00:00Z",
		Sequences: subjects.Sequences{
			created: {"orders.created": 40},
			shipped: {"orders.shipped": 101},
		},
	}, streamInfo("2026-12-02T12:00:00Z", 0), cfg)
	if err != nil {
		t.Fatalf("UpdateDispatcherState() error = %v", err)
	}

	if state.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want the recreated stream epoch", state.Epoch)
	}
	if got := state.Sequences[created]["orders.created"]; got != 1 {
		t.Errorf("orders.created activation = %d, want 1", got)
	}
	if got := state.Sequences[shipped]["orders.shipped"]; got != 1 {
		t.Errorf("orders.shipped activation = %d, want 1", got)
	}
}

func TestUpdateDispatcherStateRejectsMissingConfigOrStream(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
`)

	if _, err := UpdateDispatcherState(DispatcherState{}, streamInfo("2026-12-02T12:00:00Z", 1), nil); err == nil {
		t.Error("UpdateDispatcherState() with nil config error = nil, want an error")
	}
	if _, err := UpdateDispatcherState(DispatcherState{}, nil, cfg); err == nil {
		t.Error("UpdateDispatcherState() with nil stream error = nil, want an error")
	}
}

func TestReadDispatcherState(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
`)

	name := cfg.Workflows["orders.created"].Name
	want := DispatcherState{
		Epoch:     "2026-12-02T12:00:00Z",
		Sequences: subjects.Sequences{name: {"orders.created": 101}},
	}
	configMap, err := RenderDispatcherConfigMap(cfg, renderTestIdentity(), want)
	if err != nil {
		t.Fatalf("RenderDispatcherConfigMap() error = %v", err)
	}

	got, err := ReadDispatcherState(configMap)
	if err != nil {
		t.Fatalf("ReadDispatcherState() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadDispatcherState() = %+v, want %+v", got, want)
	}

	empty, err := ReadDispatcherState(nil)
	if err != nil {
		t.Fatalf("ReadDispatcherState(nil) error = %v", err)
	}
	if !reflect.DeepEqual(empty, DispatcherState{}) {
		t.Errorf("ReadDispatcherState(nil) = %+v, want empty state", empty)
	}
}

func TestReadDispatcherStateRejectsInvalidConfigMap(t *testing.T) {
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		wantErr   []string
	}{
		{
			name:      "missing key",
			configMap: &corev1.ConfigMap{},
			wantErr:   []string{DispatcherConfigMapKey},
		},
		{
			name: "invalid data",
			configMap: &corev1.ConfigMap{
				Data: map[string]string{DispatcherConfigMapKey: "workflows: ["},
			},
			wantErr: []string{DispatcherConfigMapKey},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadDispatcherState(tt.configMap)
			if err == nil {
				t.Fatal("ReadDispatcherState() error = nil, want an error")
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func streamInfo(created string, lastSequence uint64) *nats.StreamInfo {
	epoch, err := time.Parse(time.RFC3339, created)
	if err != nil {
		panic(err)
	}
	return &nats.StreamInfo{
		Created: epoch,
		State:   nats.StreamState{LastSeq: lastSequence},
	}
}
