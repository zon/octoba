//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
)

func TestPlanExecutorCreatesConsumersAndKeepsGoing(t *testing.T) {
	bad := testConfigMap("octoba", "bad-dispatcher", `
workflows:
  bad:
    patterns:
      bad.created: 1
`)
	bad.Labels[partOfLabel] = "repository"
	bad.Labels[instanceLabel] = "bad"

	good := testConfigMap("octoba", "good-dispatcher", `
workflows:
  good:
    patterns:
      good.created: 5
`)
	good.Labels[partOfLabel] = "repository"
	good.Labels[instanceLabel] = "good"

	stream := newFakeJetStream("octoba")
	stream.addErrors[ConsumerNameMust(t, bad)] = errors.New("invalid filter")

	plan := BuildPlan([]*corev1.ConfigMap{bad, good})
	executor := &PlanExecutor{
		JetStream: stream,
		Stream:    "octoba",
		AckWait:   2 * time.Hour,
	}
	failures := executor.Execute(context.Background(), plan)

	if len(failures) != 1 {
		t.Fatalf("Execute() has %d failures, want 1: %v", len(failures), failures)
	}
	if failures[0].ConfigMap != "octoba/bad-dispatcher" {
		t.Errorf("failure ConfigMap = %q, want octoba/bad-dispatcher", failures[0].ConfigMap)
	}
	if !stream.has(ConsumerNameMust(t, good)) {
		t.Error("good consumer was not created")
	}
	if stream.has(ConsumerNameMust(t, bad)) {
		t.Error("bad consumer was created")
	}
}

func TestPlanExecutorConsumerSettings(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders-created:
    patterns:
      orders.created: 42
      orders.*: 20
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	stream := newFakeJetStream("octoba")
	executor := &PlanExecutor{
		JetStream: stream,
		Stream:    "octoba",
		AckWait:   2 * time.Hour,
	}
	failures := executor.Execute(context.Background(), BuildPlan([]*corev1.ConfigMap{configMap}))
	if len(failures) != 0 {
		t.Fatalf("Execute() failures = %v, want none", failures)
	}

	name := ConsumerNameMust(t, configMap)
	config := stream.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not created", name)
	}
	if config.Durable != name || config.Name != name {
		t.Errorf("consumer name = %q/%q, want %q", config.Durable, config.Name, name)
	}
	if config.Description != "repository/orders" {
		t.Errorf("description = %q, want repository/orders", config.Description)
	}
	if config.DeliverPolicy != nats.DeliverByStartSequencePolicy {
		t.Errorf("deliver policy = %v, want by start sequence", config.DeliverPolicy)
	}
	if config.OptStartSeq != 20 {
		t.Errorf("start sequence = %d, want 20", config.OptStartSeq)
	}
	if config.AckPolicy != nats.AckExplicitPolicy {
		t.Errorf("ack policy = %v, want explicit", config.AckPolicy)
	}
	if config.AckWait != 2*time.Hour {
		t.Errorf("ack wait = %s, want 2h", config.AckWait)
	}
	if config.MaxDeliver != -1 {
		t.Errorf("max deliver = %d, want -1", config.MaxDeliver)
	}
	if config.MaxAckPending != 1 {
		t.Errorf("max ack pending = %d, want 1", config.MaxAckPending)
	}
	if len(config.FilterSubjects) != 1 || config.FilterSubjects[0] != "orders.*" {
		t.Errorf("filters = %v, want [orders.*]", config.FilterSubjects)
	}
	if config.DeliverSubject != "" {
		t.Errorf("deliver subject = %q, want a pull consumer", config.DeliverSubject)
	}
}

func TestPlanExecutorAttachesToExistingConsumer(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders-created:
    patterns:
      orders.created: 42
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	stream := newFakeJetStream("octoba")
	name := ConsumerNameMust(t, configMap)
	stream.consumers[name] = &nats.ConsumerInfo{Name: name, Config: nats.ConsumerConfig{Durable: name}}

	executor := &PlanExecutor{JetStream: stream, Stream: "octoba", AckWait: time.Hour}
	failures := executor.Execute(context.Background(), BuildPlan([]*corev1.ConfigMap{configMap}))
	if len(failures) != 0 {
		t.Fatalf("Execute() failures = %v, want none", failures)
	}
	if stream.added(name) != 0 {
		t.Errorf("consumer was added %d times, want 0", stream.added(name))
	}
}

func TestPlanExecutorReplacementRecreatesMismatchedConsumer(t *testing.T) {
	stream := newFakeJetStream("octoba")
	name := "octoba-orders"
	stream.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			Name:           name,
			Description:    "repository/orders",
			DeliverPolicy:  nats.DeliverByStartSequencePolicy,
			OptStartSeq:    1,
			AckPolicy:      nats.AckExplicitPolicy,
			AckWait:        time.Hour,
			MaxDeliver:     -1,
			MaxAckPending:  1,
			FilterSubjects: []string{"orders.old"},
		},
	}
	executor := &PlanExecutor{JetStream: stream, Stream: "octoba", AckWait: time.Hour}
	plan := &Plan{Operations: []Operation{{
		Action:    ActionEnsureConsumer,
		ConfigMap: "octoba/orders",
		Consumer: ConsumerSpec{
			Name:          name,
			Description:   "repository/orders",
			Filters:       []string{"orders.created"},
			StartSequence: 42,
		},
		Replace: true,
	}}}

	failures := executor.Execute(context.Background(), plan)
	if len(failures) != 0 {
		t.Fatalf("Execute() failures = %v, want none", failures)
	}
	if stream.deleted(name) != 1 {
		t.Errorf("consumer was deleted %d times, want 1", stream.deleted(name))
	}
	if stream.added(name) != 1 {
		t.Errorf("consumer was added %d times, want 1", stream.added(name))
	}
	config := stream.config(name)
	if config == nil {
		t.Fatalf("consumer %q was not recreated", name)
	}
	if config.OptStartSeq != 42 {
		t.Errorf("start sequence = %d, want 42", config.OptStartSeq)
	}
	if len(config.FilterSubjects) != 1 || config.FilterSubjects[0] != "orders.created" {
		t.Errorf("filters = %v, want [orders.created]", config.FilterSubjects)
	}
}

func TestPlanExecutorReplacementKeepsMatchingConsumer(t *testing.T) {
	stream := newFakeJetStream("octoba")
	name := "octoba-orders"
	executor := &PlanExecutor{JetStream: stream, Stream: "octoba", AckWait: time.Hour}
	spec := ConsumerSpec{
		Name:          name,
		Description:   "repository/orders",
		Filters:       []string{"orders.created"},
		StartSequence: 42,
	}
	stream.consumers[name] = &nats.ConsumerInfo{Name: name, Config: *executor.consumerConfig(spec)}
	plan := &Plan{Operations: []Operation{{
		Action:    ActionEnsureConsumer,
		ConfigMap: "octoba/orders",
		Consumer:  spec,
		Replace:   true,
	}}}

	failures := executor.Execute(context.Background(), plan)
	if len(failures) != 0 {
		t.Fatalf("Execute() failures = %v, want none", failures)
	}
	if stream.deleted(name) != 0 || stream.added(name) != 0 {
		t.Errorf("consumer was deleted %d times and added %d times, want none", stream.deleted(name), stream.added(name))
	}
}

func TestPlanExecutorReplacementReportsConsumerConflict(t *testing.T) {
	stream := newFakeJetStream("octoba")
	name := "octoba-orders"
	stream.addErrors[name] = nats.ErrConsumerNameAlreadyInUse
	executor := &PlanExecutor{JetStream: stream, Stream: "octoba", AckWait: time.Hour}
	plan := &Plan{Operations: []Operation{{
		Action:    ActionEnsureConsumer,
		ConfigMap: "octoba/orders",
		Consumer: ConsumerSpec{
			Name:          name,
			Description:   "repository/orders",
			Filters:       []string{"orders.created"},
			StartSequence: 42,
		},
		Replace: true,
	}}}

	failures := executor.Execute(context.Background(), plan)
	if len(failures) != 1 {
		t.Fatalf("Execute() has %d failures, want 1: %v", len(failures), failures)
	}
	if !errors.Is(failures[0].Err, nats.ErrConsumerNameAlreadyInUse) {
		t.Errorf("failure = %v, want consumer name in use", failures[0].Err)
	}
}

func TestPlanExecutorCancelledContextSkipsValidation(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders-created:
    patterns:
      orders.created: 42
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	stream := newFakeJetStream("octoba")
	executor := &PlanExecutor{JetStream: stream, Stream: "octoba", AckWait: time.Hour}
	name := ConsumerNameMust(t, configMap)
	plan := &Plan{
		Operations: []Operation{{
			Action:    ActionEnsureConsumer,
			ConfigMap: "octoba/orders-dispatcher",
			Consumer: ConsumerSpec{
				Name:          name,
				Filters:       []string{"orders.created"},
				StartSequence: 1,
			},
			Replace: true,
		}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	failures := executor.Execute(ctx, plan)
	if len(failures) != 1 {
		t.Fatalf("Execute() failures = %v, want one context cancellation failure", failures)
	}
	if !errors.Is(failures[0].Err, context.Canceled) {
		t.Errorf("failure = %v, want context.Canceled", failures[0].Err)
	}
	if got := stream.streamInfoCalls(); got != 0 {
		t.Errorf("StreamInfo was called %d times after cancellation, want 0", got)
	}
	if stream.has(name) {
		t.Error("consumer was created after cancellation")
	}
}

func TestReconcileRecordsOneConfigFailureAndReconcilesTheOther(t *testing.T) {
	bad := testConfigMap("octoba", "bad-dispatcher", "[")
	bad.Labels[partOfLabel] = "repository"
	bad.Labels[instanceLabel] = "bad"

	good := testConfigMap("octoba", "good-dispatcher", `
workflows:
  good:
    patterns:
      good.created: 5
`)
	good.Labels[partOfLabel] = "repository"
	good.Labels[instanceLabel] = "good"

	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{bad, good})
	stream := newFakeJetStream("octoba")
	recorder := &fakeRecorder{}
	reconciler := &Reconciler{
		Kubernetes: kubernetes,
		Stream:     stream,
		Namespace:  "octoba",
		StreamName: "octoba",
		Settings:   Settings{DispatchTimeout: time.Hour},
		Recorder:   recorder,
	}

	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if !stream.has(ConsumerNameMust(t, good)) {
		t.Error("good consumer was not created")
	}
	if stream.has(ConsumerNameMust(t, bad)) {
		t.Error("bad consumer was created")
	}
	if len(recorder.failures) != 1 {
		t.Fatalf("recorded %d failures, want 1: %v", len(recorder.failures), recorder.failures)
	}
	if recorder.failures[0].configMap != "octoba/bad-dispatcher" {
		t.Errorf("recorded ConfigMap = %q, want octoba/bad-dispatcher", recorder.failures[0].configMap)
	}
}

func TestReconcileReturnsInitialConnectionFailure(t *testing.T) {
	kubernetes := newFakeKubernetes(nil)
	kubernetes.listErr = errors.New("connection refused")
	reconciler := &Reconciler{
		Kubernetes: kubernetes,
		Stream:     newFakeJetStream("octoba"),
		Namespace:  "octoba",
		StreamName: "octoba",
	}

	err := reconciler.Reconcile(context.Background())
	if err == nil || !errors.Is(err, kubernetes.listErr) {
		t.Fatalf("Reconcile() error = %v, want %v", err, kubernetes.listErr)
	}
}

func TestRunRetriesAfterInitialReconcileFailure(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.listErr = errors.New("connection refused")
	kubernetes.watchErr = errors.New("watch unavailable")
	stream := newFakeJetStream("octoba")
	reconciler := &Reconciler{
		Kubernetes:     kubernetes,
		Stream:         stream,
		Namespace:      "octoba",
		StreamName:     "octoba",
		ResyncPeriod:   time.Hour,
		ReconnectDelay: time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- reconciler.Run(ctx) }()

	waitFor(t, func() bool { return kubernetes.listCount() >= 1 })
	kubernetes.setListErr(nil)
	waitFor(t, func() bool { return stream.has(ConsumerNameMust(t, configMap)) })

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
}

func TestRunReconcilesOnStartupAndPeriodicInterval(t *testing.T) {
	first := testConfigMap("octoba", "first-dispatcher", `
workflows:
  first:
    patterns:
      first.created: 1
`)
	first.Labels[partOfLabel] = "repository"
	first.Labels[instanceLabel] = "first"

	second := testConfigMap("octoba", "second-dispatcher", `
workflows:
  second:
    patterns:
      second.created: 1
`)
	second.Labels[partOfLabel] = "repository"
	second.Labels[instanceLabel] = "second"

	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{first})
	kubernetes.watchFunc = func() watch.Interface { return watch.NewFake() }
	stream := newFakeJetStream("octoba")
	reconciler := &Reconciler{
		Kubernetes:     kubernetes,
		Stream:         stream,
		Namespace:      "octoba",
		StreamName:     "octoba",
		ResyncPeriod:   10 * time.Millisecond,
		ReconnectDelay: time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- reconciler.Run(ctx) }()

	waitFor(t, func() bool { return stream.has(ConsumerNameMust(t, first)) })
	kubernetes.setConfigMaps([]*corev1.ConfigMap{first, second})
	waitFor(t, func() bool { return stream.has(ConsumerNameMust(t, second)) })

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
}

func TestRunReconcilesAfterWatchReconnect(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)
	configMap.Labels[partOfLabel] = "repository"
	configMap.Labels[instanceLabel] = "orders"

	kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
	kubernetes.watchFunc = func() watch.Interface {
		watcher := watch.NewFake()
		watcher.Stop()
		return watcher
	}
	reconciler := &Reconciler{
		Kubernetes:     kubernetes,
		Stream:         newFakeJetStream("octoba"),
		Namespace:      "octoba",
		StreamName:     "octoba",
		ResyncPeriod:   time.Hour,
		ReconnectDelay: time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- reconciler.Run(ctx) }()

	waitFor(t, func() bool { return kubernetes.listCount() >= 2 })

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
}

type eventLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *eventLog) record(entry string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

func (l *eventLog) list() []string {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

type fakeRecorder struct {
	failures []recordedFailure
}

type recordedFailure struct {
	configMap string
	err       error
}

func (r *fakeRecorder) RecordConfigError(configMap string, err error) {
	r.failures = append(r.failures, recordedFailure{configMap: configMap, err: err})
}

type fakeJetStream struct {
	mu             sync.Mutex
	stream         string
	created        time.Time
	consumers      map[string]*nats.ConsumerInfo
	configs        map[string]*nats.ConsumerConfig
	subjects       []string
	addErrors      map[string]error
	deleteErrors   map[string]error
	consumerErrors map[string]error
	addCounts      map[string]int
	deleteCounts   map[string]int
	streamInfos    int
	events         *eventLog
}

func newFakeJetStream(stream string) *fakeJetStream {
	return &fakeJetStream{
		stream:         stream,
		consumers:      make(map[string]*nats.ConsumerInfo),
		configs:        make(map[string]*nats.ConsumerConfig),
		addErrors:      make(map[string]error),
		deleteErrors:   make(map[string]error),
		consumerErrors: make(map[string]error),
		addCounts:      make(map[string]int),
		deleteCounts:   make(map[string]int),
	}
}

func (f *fakeJetStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streamInfos++
	subjects := f.subjects
	if len(subjects) == 0 {
		subjects = []string{">"}
	}
	return &nats.StreamInfo{Config: nats.StreamConfig{Name: name, Subjects: subjects}, Created: f.created}, nil
}

func (f *fakeJetStream) streamInfoCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streamInfos
}

func (f *fakeJetStream) ConsumerNames(stream string, options ...nats.JSOpt) <-chan string {
	f.mu.Lock()
	defer f.mu.Unlock()

	names := make(chan string, len(f.consumers))
	for name := range f.consumers {
		names <- name
	}
	close(names)
	return names
}

func (f *fakeJetStream) ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.consumerErrors[consumer]; err != nil {
		return nil, err
	}
	info, ok := f.consumers[consumer]
	if !ok {
		return nil, nats.ErrConsumerNotFound
	}
	return info, nil
}

func (f *fakeJetStream) AddConsumer(stream string, config *nats.ConsumerConfig, options ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addCounts[config.Name]++
	if err := f.addErrors[config.Name]; err != nil {
		return nil, err
	}
	stored := *config
	f.configs[config.Name] = &stored
	info := &nats.ConsumerInfo{Name: config.Name, Config: stored}
	f.consumers[config.Name] = info
	f.events.record("add:" + config.Name)
	return info, nil
}

func (f *fakeJetStream) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteCounts[consumer]++
	if err := f.deleteErrors[consumer]; err != nil {
		return err
	}
	delete(f.consumers, consumer)
	delete(f.configs, consumer)
	f.events.record("delete:" + consumer)
	return nil
}

func (f *fakeJetStream) clearDeleteError(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.deleteErrors, name)
}

func (f *fakeJetStream) has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.consumers[name]
	return ok
}

func (f *fakeJetStream) config(name string) *nats.ConsumerConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configs[name]
}

func (f *fakeJetStream) added(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addCounts[name]
}

func (f *fakeJetStream) deleted(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deleteCounts[name]
}

type fakeKubernetes struct {
	mu         sync.Mutex
	configMaps []*corev1.ConfigMap
	states     map[string]*corev1.ConfigMap
	listErr    error
	watchErr   error
	updateErr  error
	watchFunc  func() watch.Interface
	lists      int
	events     *eventLog
}

func newFakeKubernetes(configMaps []*corev1.ConfigMap) *fakeKubernetes {
	return &fakeKubernetes{
		configMaps: configMaps,
		states:     make(map[string]*corev1.ConfigMap),
	}
}

func (f *fakeKubernetes) ListConfigMaps(ctx context.Context, options metav1.ListOptions) (*corev1.ConfigMapList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	if f.listErr != nil {
		return nil, f.listErr
	}
	list := &corev1.ConfigMapList{ResourceVersion: fmt.Sprintf("%d", f.lists)}
	for _, configMap := range f.configMaps {
		if matchesLabelSelector(configMap.Labels, options.LabelSelector) {
			list.Items = append(list.Items, *configMap.DeepCopy())
		}
	}
	for _, state := range f.states {
		if matchesLabelSelector(state.Labels, options.LabelSelector) {
			list.Items = append(list.Items, *state.DeepCopy())
		}
	}
	return list, nil
}

func matchesLabelSelector(labels map[string]string, selector string) bool {
	if selector == "" {
		return true
	}
	for _, term := range strings.Split(selector, ",") {
		key, value, ok := strings.Cut(term, "=")
		if !ok {
			return false
		}
		if labels[key] != value {
			return false
		}
	}
	return true
}

func (f *fakeKubernetes) WatchConfigMaps(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.watchErr != nil {
		return nil, f.watchErr
	}
	if f.watchFunc != nil {
		return f.watchFunc(), nil
	}
	return watch.NewFake(), nil
}

func (f *fakeKubernetes) GetConfigMap(ctx context.Context, namespace, name string) (*corev1.ConfigMap, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.states[name]
	if !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, name)
	}
	return state.DeepCopy(), nil
}

func (f *fakeKubernetes) CreateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	stored := configMap.DeepCopy()
	f.states[stored.Name] = stored
	f.events.record("state-create:" + stored.Name)
	return stored.DeepCopy(), nil
}

func (f *fakeKubernetes) UpdateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	stored := configMap.DeepCopy()
	f.states[stored.Name] = stored
	f.events.record("state-update:" + stored.Name)
	return stored.DeepCopy(), nil
}

func (f *fakeKubernetes) DeleteConfigMap(ctx context.Context, namespace, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.states, name)
	f.events.record("state-delete:" + name)
	return nil
}

func (f *fakeKubernetes) setState(configMap *corev1.ConfigMap) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[configMap.Name] = configMap.DeepCopy()
}

func (f *fakeKubernetes) state(name string) *corev1.ConfigMap {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states[name]
}

func (f *fakeKubernetes) setConfigMaps(configMaps []*corev1.ConfigMap) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.configMaps = configMaps
}

func (f *fakeKubernetes) setListErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listErr = err
}

func (f *fakeKubernetes) listCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition was not met before the deadline")
}
