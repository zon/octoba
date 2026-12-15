//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReconcileDeletesConsumerAndStateAfterConfigMapDeletion(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	state := State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    42,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}
	stateConfigMap := startupStateConfigMap(t, configMap, state)
	name := ConsumerNameMust(t, configMap)

	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    40,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}

	kubernetes.setConfigMaps(nil)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	if stream.has(name) {
		t.Errorf("consumer %q still exists after its ConfigMap was deleted", name)
	}
	if kubernetes.state(stateConfigMap.Name) != nil {
		t.Errorf("state ConfigMap %q still exists after its ConfigMap was deleted", stateConfigMap.Name)
	}
}

func TestReconcileDeletesConsumerAndStateWhenConfigHasNoPatterns(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows: {}
`)
	stateConfigMap := startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    42,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	})
	name := ConsumerNameMust(t, configMap)

	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.has(name) {
		t.Errorf("consumer %q still exists for a config with no patterns", name)
	}
	if kubernetes.state(stateConfigMap.Name) != nil {
		t.Errorf("state ConfigMap %q still exists for a config with no patterns", stateConfigMap.Name)
	}
}

func TestReconcileStartupRemovesOrphansAndKeepsOtherResources(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	stateConfigMap := startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    42,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	})
	orphanState := startupStateConfigMap(t, startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  absent:
    patterns:
      absent.created: 1
`), State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    1,
		Workflows: map[string]map[string]uint64{"absent": {"absent.created": 1}},
	})
	orphanState.Name = ConsumerPrefix + "orphan" + stateConfigMapSuffix

	stream := newFakeJetStream("octoba")
	stream.consumers[ConsumerPrefix+"orphan"] = &nats.ConsumerInfo{Name: ConsumerPrefix + "orphan"}
	stream.consumers["other-consumer"] = &nats.ConsumerInfo{Name: "other-consumer"}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)
	kubernetes.setState(orphanState)
	kubernetes.states["unmanaged"+stateConfigMapSuffix] = &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "unmanaged" + stateConfigMapSuffix, Namespace: "octoba"},
	}

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.has(ConsumerPrefix + "orphan") {
		t.Error("orphan consumer still exists")
	}
	if !stream.has("other-consumer") {
		t.Error("consumer without the octoba prefix was deleted")
	}
	if kubernetes.state(orphanState.Name) != nil {
		t.Error("orphan state ConfigMap still exists")
	}
	if kubernetes.state(stateConfigMap.Name) == nil {
		t.Error("state ConfigMap for the live ConfigMap was deleted")
	}
	if kubernetes.state("unmanaged"+stateConfigMapSuffix) == nil {
		t.Error("unmanaged state ConfigMap was deleted")
	}
}

func TestReconcileDeletesOrphansOnlyAfterConfigMapListSyncs(t *testing.T) {
	name := ConsumerPrefix + "orphan"
	stateName := name + stateConfigMapSuffix
	orphanState := startupStateConfigMap(t, startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  absent:
    patterns:
      absent.created: 1
`), State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    1,
		Workflows: map[string]map[string]uint64{"absent": {"absent.created": 1}},
	})
	orphanState.Name = stateName

	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{Name: name}
	kubernetes := newFakeKubernetes(nil)
	kubernetes.setState(orphanState)
	kubernetes.listErr = errors.New("ConfigMap list has not synced")

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile() error = nil, want the list error")
	}
	if !stream.has(name) || kubernetes.state(stateName) == nil {
		t.Fatal("orphans were deleted before the ConfigMap list synced")
	}

	kubernetes.listErr = nil
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if stream.has(name) {
		t.Error("orphan consumer still exists after the list synced")
	}
	if kubernetes.state(stateName) != nil {
		t.Error("orphan state ConfigMap still exists after the list synced")
	}
}

func TestReconcileReappliedConfigStartsAtNewActivations(t *testing.T) {
	previous := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	previousState := startupStateConfigMap(t, previous, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    100,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	})
	previousName := ConsumerNameMust(t, previous)

	stream := newFakeJetStream("octoba")
	stream.consumers[previousName] = &nats.ConsumerInfo{
		Name:     previousName,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        previousName,
			OptStartSeq:    40,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{previous})
	kubernetes.setState(previousState)
	reconciler := startupReconciler(kubernetes, stream)

	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	kubernetes.setConfigMaps(nil)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("delete Reconcile() error = %v", err)
	}

	reapplied := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 150
`)
	kubernetes.setConfigMaps([]*corev1.ConfigMap{reapplied})
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("reapply Reconcile() error = %v", err)
	}

	name := ConsumerNameMust(t, reapplied)
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if consumer.OptStartSeq != 150 {
		t.Errorf("start sequence = %d, want the new activation 150", consumer.OptStartSeq)
	}
	stateName, err := StateConfigMapName(reapplied)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 150 {
		t.Errorf("activation = %d, want 150", recorded.Workflows["orders-created"]["orders.created"])
	}
	config, err := readConfig(reapplied)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	workflow := config.Workflows["orders-created"]
	if workflow.Triggers("orders.created", 149) {
		t.Error("message published while the ConfigMap was absent triggered the workflow")
	}
	if !workflow.Triggers("orders.created", 150) {
		t.Error("message at the new activation did not trigger the workflow")
	}
}

func TestReconcileRecreatedStreamStopsConfigWithoutTouchingConsumer(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	stateConfigMap := startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    42,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	})
	name := ConsumerNameMust(t, configMap)

	stream := newFakeJetStream("octoba")
	stream.created = mustTime(t, "2026-12-03T12:00:00Z")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    40,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)
	events := &eventLog{}
	stream.events = events
	kubernetes.events = events
	recorder := &fakeRecorder{}

	reconciler := startupReconciler(kubernetes, stream)
	reconciler.Recorder = recorder
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if got := events.list(); len(got) != 0 {
		t.Errorf("recreated stream performed %v, want no operations", got)
	}
	if !stream.has(name) {
		t.Error("consumer was removed after the stream recreation")
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Epoch != "2026-12-02T12:00:00Z" || recorded.Resume != 42 {
		t.Errorf("state changed after the stream recreation: %+v", recorded)
	}
	if len(recorder.failures) != 1 {
		t.Fatalf("recorded %d failures, want 1: %v", len(recorder.failures), recorder.failures)
	}
	if !strings.Contains(recorder.failures[0].err.Error(), "epoch") {
		t.Errorf("failure = %v, want an epoch error", recorder.failures[0].err)
	}
}

func TestReconcileApplyAfterStreamRecreationResumesDispatch(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	stateConfigMap := startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    42,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	})
	name := ConsumerNameMust(t, configMap)

	stream := newFakeJetStream("octoba")
	stream.created = mustTime(t, "2026-12-03T12:00:00Z")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    40,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)
	reconciler := startupReconciler(kubernetes, stream)

	applied := startupConfigMap(`
epoch: "2026-12-03T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 1
`)
	kubernetes.setConfigMaps([]*corev1.ConfigMap{applied})
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.deleted(name) != 1 || stream.added(name) != 1 {
		t.Errorf("consumer was deleted %d times and added %d times, want one each", stream.deleted(name), stream.added(name))
	}
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if consumer.OptStartSeq != 1 {
		t.Errorf("start sequence = %d, want the new activation 1", consumer.OptStartSeq)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Epoch != "2026-12-03T12:00:00Z" {
		t.Errorf("state epoch = %q, want the applied epoch", recorded.Epoch)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 1 {
		t.Errorf("activation = %d, want 1", recorded.Workflows["orders-created"]["orders.created"])
	}
	if !slices.Equal(consumer.FilterSubjects, []string{"orders.created"}) {
		t.Errorf("filters = %v, want [orders.created]", consumer.FilterSubjects)
	}
}

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("time.Parse(%q) error = %v", value, err)
	}
	return parsed
}
