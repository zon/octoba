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
)

func TestReconcileAttachesToMatchingConsumer(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.*: 20
`)
	config, err := readConfig(configMap)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	state := StateFromConfig(config)
	state.Resume = 42
	stateConfigMap := startupStateConfigMap(t, configMap, state)

	name := ConsumerNameMust(t, configMap)
	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    20,
			FilterSubjects: []string{"orders.*"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.added(name) != 0 {
		t.Errorf("consumer was added %d times, want 0", stream.added(name))
	}
	if stream.deleted(name) != 0 {
		t.Errorf("consumer was deleted %d times, want 0", stream.deleted(name))
	}
	if stream.consumers[name].AckFloor.Stream != 99 {
		t.Errorf("ack floor = %d, want 99", stream.consumers[name].AckFloor.Stream)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 42 {
		t.Errorf("state resume = %d, want 42", recorded.Resume)
	}
}

func TestReconcileCreatesMissingConsumerAtResume(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.*: 20
`)
	config, err := readConfig(configMap)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	state := StateFromConfig(config)
	state.Resume = 42
	stateConfigMap := startupStateConfigMap(t, configMap, state)

	stream := newFakeJetStream("octoba")
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerNameMust(t, configMap)
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if consumer.OptStartSeq != 42 {
		t.Errorf("start sequence = %d, want 42", consumer.OptStartSeq)
	}
	if stream.deleted(name) != 0 {
		t.Errorf("consumer was deleted %d times, want 0", stream.deleted(name))
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 42 {
		t.Errorf("state resume = %d, want 42", recorded.Resume)
	}
}

func TestReconcileCreatesMissingStateAndAttachesExistingConsumer(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.*: 20
`)
	name := ConsumerNameMust(t, configMap)
	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    20,
			FilterSubjects: []string{"orders.*"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 100 {
		t.Errorf("state resume = %d, want the saved position 100", recorded.Resume)
	}
	if recorded.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("state epoch = %q, want the config epoch", recorded.Epoch)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 40 {
		t.Errorf("state did not record the config patterns: %+v", recorded.Workflows)
	}
	if stream.added(name) != 0 {
		t.Errorf("consumer was added %d times, want 0", stream.added(name))
	}
	if stream.deleted(name) != 0 {
		t.Errorf("consumer was deleted %d times, want 0", stream.deleted(name))
	}
}

func TestReconcileCreatesMissingStateAndConsumerAtEarliestActivation(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.shipped: 101
`)
	stream := newFakeJetStream("octoba")
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerNameMust(t, configMap)
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if consumer.OptStartSeq != 40 {
		t.Errorf("start sequence = %d, want the earliest activation 40", consumer.OptStartSeq)
	}
	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 40 {
		t.Errorf("state resume = %d, want the earliest activation 40", recorded.Resume)
	}
}

func TestReconcileMissingStateUsesConsumerStartWhenNoAck(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
`)
	name := ConsumerNameMust(t, configMap)
	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    15,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 15 {
		t.Errorf("state resume = %d, want the consumer start 15", recorded.Resume)
	}
}

func TestReconcileMissingConsumerAndChangedStateStartsAtChangedActivation(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 60
`)
	state := State{
		Epoch:  "2026-12-02T12:00:00Z",
		Resume: 100,
		Workflows: map[string]map[string]uint64{
			"orders-created": {"orders.created": 40},
		},
	}
	stateConfigMap := startupStateConfigMap(t, configMap, state)

	stream := newFakeJetStream("octoba")
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	name := ConsumerNameMust(t, configMap)
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want the changed activation 60", consumer.OptStartSeq)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 60 {
		t.Errorf("state resume = %d, want 60", recorded.Resume)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 60 {
		t.Errorf("state did not record the new activation: %+v", recorded.Workflows)
	}
	if stream.deleted(name) != 0 {
		t.Errorf("missing consumer was deleted %d times, want 0", stream.deleted(name))
	}
}

func TestReconcileReplacesConsumerWithDifferentFilters(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.*: 20
`)
	config, err := readConfig(configMap)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	state := StateFromConfig(config)
	state.Resume = 42
	stateConfigMap := startupStateConfigMap(t, configMap, state)

	name := ConsumerNameMust(t, configMap)
	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:     name,
		AckFloor: nats.SequenceInfo{Stream: 99},
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    1,
			FilterSubjects: []string{"old.*"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(stateConfigMap)

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.deleted(name) != 1 {
		t.Errorf("consumer was deleted %d times, want 1", stream.deleted(name))
	}
	if stream.added(name) != 1 {
		t.Errorf("consumer was added %d times, want 1", stream.added(name))
	}
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if consumer.OptStartSeq != 42 {
		t.Errorf("start sequence = %d, want the saved resume 42", consumer.OptStartSeq)
	}
	if len(consumer.FilterSubjects) != 1 || consumer.FilterSubjects[0] != "orders.*" {
		t.Errorf("filters = %v, want [orders.*]", consumer.FilterSubjects)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 42 {
		t.Errorf("state resume = %d, want 42", recorded.Resume)
	}
}

func TestReconcileReplacementWritesStateAfterRecreatingConsumer(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-03T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    patterns:
      orders.created: 60
`)
	name := ConsumerNameMust(t, configMap)
	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}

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
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    40,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}))
	events := &eventLog{}
	stream.events = events
	kubernetes.events = events

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	want := []string{"delete:" + name, "add:" + name, "state-update:" + stateName}
	if got := events.list(); !slices.Equal(got, want) {
		t.Errorf("replacement order = %v, want %v", got, want)
	}
	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if len(consumer.FilterSubjects) != 1 || consumer.FilterSubjects[0] != "orders.created" {
		t.Errorf("filters = %v, want only the new filter", consumer.FilterSubjects)
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want 60", consumer.OptStartSeq)
	}
}

func TestReconcileReplacementKeepsOldConsumerWhenFilterIsInvalid(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  billing-created:
    patterns:
      billing.created: 60
`)
	name := ConsumerNameMust(t, configMap)
	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}

	stream := newFakeJetStream("octoba")
	stream.subjects = []string{"orders.>"}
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
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    40,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}))
	recorder := &fakeRecorder{}

	reconciler := startupReconciler(kubernetes, stream)
	reconciler.Recorder = recorder
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if stream.has(name) {
		consumer := stream.consumers[name]
		if len(consumer.Config.FilterSubjects) != 1 || consumer.Config.FilterSubjects[0] != "orders.created" {
			t.Errorf("kept consumer filters = %v, want the old filters", consumer.Config.FilterSubjects)
		}
	} else {
		t.Error("old consumer was deleted")
	}
	if stream.deleted(name) != 0 {
		t.Errorf("consumer was deleted %d times, want 0", stream.deleted(name))
	}
	if stream.added(name) != 0 {
		t.Errorf("consumer was added %d times, want 0", stream.added(name))
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 40 {
		t.Errorf("state resume = %d, want the old resume 40", recorded.Resume)
	}
	if _, ok := recorded.Workflows["orders-created"]; !ok {
		t.Errorf("state workflows = %+v, want the old workflows", recorded.Workflows)
	}
	if len(recorder.failures) != 1 {
		t.Fatalf("recorded %d failures, want 1: %v", len(recorder.failures), recorder.failures)
	}
	if !strings.Contains(recorder.failures[0].err.Error(), "filter") {
		t.Errorf("failure = %v, want a filter error", recorder.failures[0].err)
	}
}

func TestReconcileRecoversFromFailedStateWrite(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 60
`)
	name := ConsumerNameMust(t, configMap)
	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}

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
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    40,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}))
	kubernetes.updateErr = errors.New("state write failed")

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	consumer := stream.config(name)
	if consumer == nil {
		t.Fatal("consumer was not recreated before the failed state write")
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want the changed activation 60", consumer.OptStartSeq)
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 40 {
		t.Errorf("state changed before the write: %+v", recorded.Workflows)
	}

	kubernetes.updateErr = nil
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	consumer = stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q is missing after retry", name)
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want the changed activation 60", consumer.OptStartSeq)
	}
	recorded, err = ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 60 {
		t.Errorf("state resume = %d, want 60", recorded.Resume)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 60 {
		t.Errorf("state workflow activation = %d, want 60", recorded.Workflows["orders-created"]["orders.created"])
	}
}

func TestReconcileRecoversFromFailedConsumerDelete(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 60
`)
	name := ConsumerNameMust(t, configMap)
	stateName, err := StateConfigMapName(configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}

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
	stream.deleteErrors[name] = errors.New("delete failed")
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    40,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}))

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if !stream.has(name) {
		t.Fatal("old consumer was removed when the delete failed")
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 40 {
		t.Errorf("state changed before the consumer replacement: %+v", recorded.Workflows)
	}

	stream.clearDeleteError(name)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want the changed activation 60", consumer.OptStartSeq)
	}
	recorded, err = ReadStateConfigMap(kubernetes.state(stateName))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 60 {
		t.Errorf("state resume = %d, want 60", recorded.Resume)
	}
	if recorded.Workflows["orders-created"]["orders.created"] != 60 {
		t.Errorf("state workflow activation = %d, want 60", recorded.Workflows["orders-created"]["orders.created"])
	}
}

func TestReconcileRecoversFromCrashAfterStateWrite(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.shipped: 60
`)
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
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:  "2026-12-02T12:00:00Z",
		Resume: 60,
		Workflows: map[string]map[string]uint64{
			"orders-created": {"orders.created": 40, "orders.shipped": 60},
		},
	}))

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	consumer := stream.config(name)
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if consumer.OptStartSeq != 60 {
		t.Errorf("start sequence = %d, want the state resume 60", consumer.OptStartSeq)
	}
	if stream.deleted(name) != 1 || stream.added(name) != 1 {
		t.Errorf("consumer was deleted %d times and added %d times, want one each", stream.deleted(name), stream.added(name))
	}
}

func TestReconcileReplacementResetsDeliveryCount(t *testing.T) {
	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    patterns:
      orders.created: 60
`)
	name := ConsumerNameMust(t, configMap)
	stream := newFakeJetStream("octoba")
	stream.consumers[name] = &nats.ConsumerInfo{
		Name:           name,
		AckFloor:       nats.SequenceInfo{Stream: 99},
		NumRedelivered: 3,
		Config: nats.ConsumerConfig{
			Durable:        name,
			OptStartSeq:    40,
			FilterSubjects: []string{"orders.created"},
		},
	}
	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.setState(startupStateConfigMap(t, configMap, State{
		Epoch:     "2026-12-02T12:00:00Z",
		Resume:    40,
		Workflows: map[string]map[string]uint64{"orders-created": {"orders.created": 40}},
	}))

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	consumer := stream.consumers[name]
	if consumer == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if consumer.NumRedelivered != 0 {
		t.Errorf("redelivery count = %d, want it reset to 0", consumer.NumRedelivered)
	}
	if consumer.AckFloor.Stream != 0 {
		t.Errorf("ack floor = %d, want it reset", consumer.AckFloor.Stream)
	}
}

func TestReconcileReloadsInPlaceChangeWithoutReplacingConsumer(t *testing.T) {
	previous := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 40
`)
	config, err := readConfig(previous)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	state := StateFromConfig(config)
	state.Resume = 42
	stateConfigMap := startupStateConfigMap(t, previous, state)

	configMap := startupConfigMap(`
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders-v2
    deadLetter: orders.failed.v2
    patterns:
      orders.created: 40
`)
	name := ConsumerNameMust(t, previous)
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
	events := &eventLog{}
	stream.events = events
	kubernetes.events = events

	reconciler := startupReconciler(kubernetes, stream)
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if got := events.list(); len(got) != 0 {
		t.Errorf("in-place change performed %v, want no operations", got)
	}
	if stream.deleted(name) != 0 || stream.added(name) != 0 {
		t.Errorf("consumer was deleted %d times and added %d times, want none", stream.deleted(name), stream.added(name))
	}
	recorded, err := ReadStateConfigMap(kubernetes.state(stateConfigMap.Name))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if recorded.Resume != 42 {
		t.Errorf("state resume = %d, want the saved 42", recorded.Resume)
	}
	current, err := readConfig(configMap)
	if err != nil {
		t.Fatalf("readConfig() error = %v", err)
	}
	if current.Workflows["orders-created"].Namespace != "orders-v2" {
		t.Errorf("namespace = %q, want the reloaded orders-v2", current.Workflows["orders-created"].Namespace)
	}
	if current.Workflows["orders-created"].DeadLetter != "orders.failed.v2" {
		t.Errorf("dead letter = %q, want the reloaded orders.failed.v2", current.Workflows["orders-created"].DeadLetter)
	}
}

func TestReconcilerAckWaitExceedsDispatchTimeout(t *testing.T) {
	reconciler := &Reconciler{Settings: Settings{DispatchTimeout: 90 * time.Minute}}
	if wait := reconciler.ackWait(); wait <= reconciler.Settings.DispatchTimeout {
		t.Errorf("ack wait = %s, want it to exceed %s", wait, reconciler.Settings.DispatchTimeout)
	}
}

func TestNakDelayIsBounded(t *testing.T) {
	previous := time.Duration(0)
	for attempt := 1; attempt <= 20; attempt++ {
		delay := NakDelay(attempt)
		if delay <= 0 {
			t.Errorf("NakDelay(%d) = %s, want a positive delay", attempt, delay)
		}
		if delay > maxNakDelay {
			t.Errorf("NakDelay(%d) = %s, want at most %s", attempt, delay, maxNakDelay)
		}
		if delay < previous {
			t.Errorf("NakDelay(%d) = %s, want it not to shrink from %s", attempt, delay, previous)
		}
		previous = delay
	}
}

func startupConfigMap(data string) *corev1.ConfigMap {
	configMap := testConfigMap("octoba", "orders-dispatcher", data)
	configMap.Labels[instanceLabel] = "orders"
	return configMap
}

func startupStateConfigMap(t *testing.T, configMap *corev1.ConfigMap, state State) *corev1.ConfigMap {
	t.Helper()

	rendered, err := RenderStateConfigMap(configMap, state)
	if err != nil {
		t.Fatalf("RenderStateConfigMap() error = %v", err)
	}
	return rendered
}

func startupReconciler(kubernetes *fakeKubernetes, stream *fakeJetStream) *Reconciler {
	return &Reconciler{
		Kubernetes: kubernetes,
		States:     kubernetes,
		Stream:     stream,
		Namespace:  "octoba",
		StreamName: "octoba",
		Settings:   Settings{DispatchTimeout: time.Hour},
	}
}
