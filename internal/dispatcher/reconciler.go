package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
)

const (
	// DispatcherLabelSelector selects dispatcher ConfigMaps.
	DispatcherLabelSelector = "app.kubernetes.io/component=dispatcher"
	// StateLabelSelector selects dispatcher state ConfigMaps.
	StateLabelSelector = "app.kubernetes.io/component=" + StateComponent
	// DefaultResyncPeriod is how often a running dispatcher reconciles.
	DefaultResyncPeriod = time.Minute
	// DefaultReconnectDelay waits before a dispatcher reconnects.
	DefaultReconnectDelay = 5 * time.Second
)

// Reconciler drives the dispatcher reconciliation loop.
type Reconciler struct {
	Kubernetes     Kubernetes
	States         StateStore
	Stream         JetStream
	Workflows      WorkflowCreator
	DeadLetters    DeadLetterPublisher
	Metrics        DispatchMetrics
	Clock          Clock
	Namespace      string
	StreamName     string
	Settings       Settings
	ResyncPeriod   time.Duration
	ReconnectDelay time.Duration
	Logger         *log.Logger
	Recorder       ErrorRecorder
	Reconnect      <-chan struct{}

	dispatchLifecycleMu sync.Mutex
	dispatchMu          sync.Mutex
	dispatchLoops       map[string]*runningDispatch
}

// Reconcile lists every dispatcher ConfigMap and reconciles it once.
func (r *Reconciler) Reconcile(ctx context.Context) error {
	_, err := r.reconcile(ctx)
	return err
}

// Run reconciles on startup, after reconnects, and on a periodic interval.
func (r *Reconciler) Run(ctx context.Context) error {
	resourceVersion, err := r.reconcileWithDispatch(ctx, true)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		r.logf("dispatcher: reconcile: %v", err)
		resourceVersion = ""
	}

	for {
		if err := r.watch(ctx, resourceVersion); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			r.logf("dispatcher: watch: %v", err)
		}
		if !r.wait(ctx, r.reconnectDelay()) {
			return nil
		}

		resourceVersion, err = r.reconcileWithDispatch(ctx, true)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			r.logf("dispatcher: reconcile: %v", err)
			resourceVersion = ""
		}
	}
}

func (r *Reconciler) reconcile(ctx context.Context) (string, error) {
	return r.reconcileWithDispatch(ctx, false)
}

func (r *Reconciler) reconcileWithDispatch(ctx context.Context, dispatch bool) (string, error) {
	if r.Kubernetes == nil {
		return "", fmt.Errorf("list dispatcher ConfigMaps: Kubernetes client is nil")
	}

	configMaps, err := r.Kubernetes.ListConfigMaps(ctx, metav1.ListOptions{LabelSelector: DispatcherLabelSelector})
	if err != nil {
		return "", fmt.Errorf("list dispatcher ConfigMaps in namespace %q: %w", r.Namespace, err)
	}

	items := make([]*corev1.ConfigMap, 0, len(configMaps.Items))
	for index := range configMaps.Items {
		configMap := &configMaps.Items[index]
		if configMap.Labels[componentLabel] != DispatcherComponent {
			continue
		}
		items = append(items, configMap)
	}
	matched, epochFailures, epochOK := r.matchingEpochConfigMaps(items)
	store := r.stateStore()
	plan := BuildPlan(matched)
	if store != nil {
		plan = BuildStartupPlan(r.startupInputs(ctx, matched))
	}
	cleanup := r.cleanupPlan(ctx, items)
	plan.Operations = append(cleanup.Operations, plan.Operations...)
	plan.Failures = append(epochFailures, plan.Failures...)
	plan.Failures = append(plan.Failures, cleanup.Failures...)
	executor := &PlanExecutor{
		JetStream: r.Stream,
		States:    store,
		Stream:    r.StreamName,
		AckWait:   r.ackWait(),
	}
	r.record(executor.Execute(ctx, plan))
	if dispatch && epochOK {
		r.restartDispatch(ctx, matched)
	}
	return configMaps.ResourceVersion, nil
}

// matchingEpochConfigMaps keeps the ConfigMaps whose recorded epoch matches the
// live stream and reports the others without touching their consumers. It
// returns false when it cannot read the stream epoch.
func (r *Reconciler) matchingEpochConfigMaps(configMaps []*corev1.ConfigMap) ([]*corev1.ConfigMap, []Failure, bool) {
	if len(configMaps) == 0 || r.Stream == nil {
		return configMaps, nil, true
	}

	stream, err := r.Stream.StreamInfo(r.StreamName)
	if err != nil {
		return nil, configFailures(configMaps, fmt.Errorf("read stream %q epoch: %w", r.StreamName, err)), false
	}
	if stream == nil {
		return nil, configFailures(configMaps, fmt.Errorf("read stream %q epoch: no stream info", r.StreamName)), false
	}

	matched := make([]*corev1.ConfigMap, 0, len(configMaps))
	var failures []Failure
	for _, configMap := range configMaps {
		config, err := readConfig(configMap)
		if err != nil {
			matched = append(matched, configMap)
			continue
		}
		if StreamEpochMatches(config.Epoch, stream.Created) {
			matched = append(matched, configMap)
			continue
		}
		failures = append(failures, Failure{
			ConfigMap: configMapKey(configMap),
			Err: fmt.Errorf(
				"stream %q creation time %s does not match epoch %s",
				r.StreamName,
				stream.Created.UTC().Format(time.RFC3339),
				config.Epoch,
			),
		})
	}
	return matched, failures, true
}

func configFailures(configMaps []*corev1.ConfigMap, err error) []Failure {
	failures := make([]Failure, 0, len(configMaps))
	for _, configMap := range configMaps {
		failures = append(failures, Failure{ConfigMap: configMapKey(configMap), Err: err})
	}
	return failures
}

// cleanupPlan removes consumers and state ConfigMaps that have no dispatcher
// ConfigMap. It runs only after the ConfigMap list has been read successfully.
func (r *Reconciler) cleanupPlan(ctx context.Context, configMaps []*corev1.ConfigMap) *Plan {
	plan := &Plan{}
	if r.Kubernetes == nil {
		return plan
	}

	stateList, err := r.Kubernetes.ListConfigMaps(ctx, metav1.ListOptions{LabelSelector: StateLabelSelector})
	if err != nil {
		plan.Failures = append(plan.Failures, Failure{
			ConfigMap: "state cleanup",
			Err:       fmt.Errorf("list state ConfigMaps in namespace %q: %w", r.Namespace, err),
		})
		return plan
	}
	states := make([]*corev1.ConfigMap, 0, len(stateList.Items))
	for index := range stateList.Items {
		states = append(states, &stateList.Items[index])
	}

	var consumers []string
	if r.Stream != nil {
		for name := range r.Stream.ConsumerNames(r.StreamName, nats.Context(ctx)) {
			consumers = append(consumers, name)
		}
	}

	return BuildCleanupPlan(CleanupInput{
		ConfigMaps: configMaps,
		States:     states,
		Consumers:  consumers,
	})
}

func (r *Reconciler) startupInputs(ctx context.Context, configMaps []*corev1.ConfigMap) []StartupInput {
	inputs := make([]StartupInput, 0, len(configMaps))
	for _, configMap := range configMaps {
		inputs = append(inputs, r.startupInput(ctx, configMap))
	}
	return inputs
}

func (r *Reconciler) startupInput(ctx context.Context, configMap *corev1.ConfigMap) StartupInput {
	input := StartupInput{ConfigMap: configMap}
	if store := r.stateStore(); store != nil {
		stateName, err := StateConfigMapName(configMap)
		if err != nil {
			input.StateErr = err
			return input
		}
		state, err := store.GetConfigMap(ctx, configMap.Namespace, stateName)
		switch {
		case err == nil:
			input.State = state
		case !apierrors.IsNotFound(err):
			input.StateErr = fmt.Errorf("read state ConfigMap %q: %w", stateName, err)
		}
	}

	consumerName, err := ConsumerName(configMap)
	if err != nil {
		input.ConsumerErr = err
		return input
	}
	if r.Stream == nil {
		input.ConsumerErr = fmt.Errorf("inspect consumer %q: JetStream client is nil", consumerName)
		return input
	}
	consumer, err := r.Stream.ConsumerInfo(r.StreamName, consumerName)
	switch {
	case err == nil:
		input.Consumer = consumer
	case !errors.Is(err, nats.ErrConsumerNotFound):
		input.ConsumerErr = fmt.Errorf("inspect consumer %q on stream %q: %w", consumerName, r.StreamName, err)
	}
	return input
}

func (r *Reconciler) stateStore() StateStore {
	if r.States != nil {
		return r.States
	}
	store, _ := r.Kubernetes.(StateStore)
	return store
}

func (r *Reconciler) watch(ctx context.Context, resourceVersion string) error {
	if r.Kubernetes == nil {
		return fmt.Errorf("watch dispatcher ConfigMaps: Kubernetes client is nil")
	}

	watcher, err := r.Kubernetes.WatchConfigMaps(ctx, metav1.ListOptions{
		LabelSelector:   DispatcherLabelSelector,
		ResourceVersion: resourceVersion,
	})
	if err != nil {
		return err
	}
	defer watcher.Stop()

	resync := time.NewTicker(r.resyncPeriod())
	defer resync.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-resync.C:
			r.reconcileLogged(ctx)
		case <-r.Reconnect:
			r.reconcileLogged(ctx)
		case event, ok := <-watcher.ResultChan():
			if !ok {
				return nil
			}
			if event.Type == watch.Error {
				return fmt.Errorf("watch event error")
			}
			r.reconcileLogged(ctx)
		}
	}
}

func (r *Reconciler) reconcileLogged(ctx context.Context) {
	if _, err := r.reconcileWithDispatch(ctx, true); err != nil {
		r.logf("dispatcher: reconcile: %v", err)
	}
}

func (r *Reconciler) record(failures []Failure) {
	for _, failure := range failures {
		r.logf("dispatcher: %s: %v", failure.ConfigMap, failure.Err)
		if r.Recorder != nil {
			r.Recorder.RecordConfigError(failure.ConfigMap, failure.Err)
		}
	}
}

func (r *Reconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock.Now()
	}
	return time.Now()
}

func (r *Reconciler) ackWait() time.Duration {
	if r.Settings.DispatchTimeout > 0 {
		return r.Settings.DispatchTimeout + time.Minute
	}
	return time.Minute
}

func (r *Reconciler) resyncPeriod() time.Duration {
	if r.ResyncPeriod > 0 {
		return r.ResyncPeriod
	}
	return DefaultResyncPeriod
}

func (r *Reconciler) reconnectDelay() time.Duration {
	if r.ReconnectDelay > 0 {
		return r.ReconnectDelay
	}
	return DefaultReconnectDelay
}

func (r *Reconciler) logf(format string, values ...any) {
	logger := r.Logger
	if logger == nil {
		logger = log.Default()
	}
	logger.Printf(format, values...)
}

func (r *Reconciler) wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
