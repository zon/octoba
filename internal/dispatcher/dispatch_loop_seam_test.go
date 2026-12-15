//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
)

func TestDispatchLoopContinuesAfterFetchDeadline(t *testing.T) {
	subscription := &fetchDeadlineSubscription{}
	stream := &fetchDeadlineStream{subscription: subscription}
	reconciler := &Reconciler{StreamName: "octoba"}

	reconciler.dispatchLoop(context.Background(), stream, "test-consumer", Config{})

	if subscription.fetches != 3 {
		t.Errorf("Fetch calls = %d, want 3", subscription.fetches)
	}
	if !subscription.unsubscribed {
		t.Error("subscription was not unsubscribed")
	}
}

type fetchDeadlineStream struct {
	JetStream
	subscription PullSubscription
}

func (s *fetchDeadlineStream) PullSubscribe(string, string, ...nats.SubOpt) (PullSubscription, error) {
	return s.subscription, nil
}

type fetchDeadlineSubscription struct {
	fetches      int
	unsubscribed bool
}

func (s *fetchDeadlineSubscription) Fetch(int, ...nats.PullOpt) ([]*nats.Msg, error) {
	s.fetches++
	switch s.fetches {
	case 1, 2:
		return nil, context.DeadlineExceeded
	default:
		return nil, errors.New("stop")
	}
}

func (s *fetchDeadlineSubscription) Unsubscribe() error {
	s.unsubscribed = true
	return nil
}

func TestStopDispatchWaitsForLoopsToExit(t *testing.T) {
	subscription := &delayedExitSubscription{
		fetchStarted: make(chan struct{}),
		release:      make(chan struct{}),
	}
	stream := &delayedExitStream{subscription: subscription}
	reconciler := &Reconciler{
		Stream:     stream,
		Workflows:  newFakeWorkflowCreator(),
		StreamName: "octoba",
	}
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)

	reconciler.restartDispatch(context.Background(), []*corev1.ConfigMap{configMap})
	<-subscription.fetchStarted

	stopped := make(chan struct{})
	go func() {
		reconciler.stopDispatch()
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("stopDispatch returned before the dispatch loop exited")
	case <-time.After(50 * time.Millisecond):
	}

	close(subscription.release)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stopDispatch did not wait for the dispatch loop")
	}
	if !subscription.unsubscribed {
		t.Error("subscription was not unsubscribed before stopDispatch returned")
	}
}

func TestRestartDispatchOnlyRestartsChangedLoops(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)
	stream := newBlockingStream()
	reconciler := &Reconciler{
		Stream:     stream,
		Workflows:  newFakeWorkflowCreator(),
		StreamName: "octoba",
	}
	consumer := ConsumerNameMust(t, configMap)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reconciler.restartDispatch(ctx, []*corev1.ConfigMap{configMap})
	first := stream.waitContext(t, consumer)

	reconciler.restartDispatch(ctx, []*corev1.ConfigMap{configMap})
	if err := first.Err(); err != nil {
		t.Fatalf("unchanged loop context error = %v, want nil", err)
	}
	if got := stream.startCount(consumer); got != 1 {
		t.Fatalf("starts after unchanged reconcile = %d, want 1", got)
	}

	updated := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.shipped: 1
`)
	reconciler.restartDispatch(ctx, []*corev1.ConfigMap{updated})
	if !errors.Is(first.Err(), context.Canceled) {
		t.Fatalf("changed loop context error = %v, want canceled", first.Err())
	}
	second := stream.waitContext(t, consumer)
	if got := stream.startCount(consumer); got != 2 {
		t.Fatalf("starts after changed reconcile = %d, want 2", got)
	}

	reconciler.restartDispatch(ctx, nil)
	if !errors.Is(second.Err(), context.Canceled) {
		t.Fatalf("removed loop context error = %v, want canceled", second.Err())
	}
	if got := stream.startCount(consumer); got != 2 {
		t.Fatalf("starts after removal = %d, want 2", got)
	}
}

func TestRestartDispatchRetriesExitedLoop(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)
	stream := &failingStream{}
	reconciler := &Reconciler{
		Stream:     stream,
		Workflows:  newFakeWorkflowCreator(),
		StreamName: "octoba",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reconciler.restartDispatch(ctx, []*corev1.ConfigMap{configMap})
	waitFor(t, func() bool {
		reconciler.dispatchMu.Lock()
		defer reconciler.dispatchMu.Unlock()
		return stream.startCount() == 1 && len(reconciler.dispatchLoops) == 0
	})

	reconciler.restartDispatch(ctx, []*corev1.ConfigMap{configMap})
	waitFor(t, func() bool { return stream.startCount() == 2 })
}

func TestReconcileSkipsDispatchRestartWhenEpochLookupFails(t *testing.T) {
	configMap := testConfigMap("octoba", "orders-dispatcher", `
workflows:
  orders:
    patterns:
      orders.created: 1
`)
	consumer := ConsumerNameMust(t, configMap)

	tests := []struct {
		name       string
		infoErr    error
		returnsNil bool
	}{
		{name: "stream info error", infoErr: errors.New("nats unavailable")},
		{name: "missing stream info", returnsNil: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			kubernetes := newFakeKubernetes([]*corev1.ConfigMap{configMap})
			stream := &epochLookupStream{
				fakeJetStream: newFakeJetStream("octoba"),
				subscriptions: newBlockingStream(),
			}
			reconciler := &Reconciler{
				Kubernetes: kubernetes,
				Stream:     stream,
				Workflows:  newFakeWorkflowCreator(),
				Namespace:  "octoba",
				StreamName: "octoba",
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			defer reconciler.stopDispatch()

			if _, err := reconciler.reconcileWithDispatch(ctx, true); err != nil {
				t.Fatalf("initial reconcileWithDispatch() error = %v", err)
			}
			loopCtx := stream.subscriptions.waitContext(t, consumer)

			stream.setStreamInfo(test.infoErr, test.returnsNil)
			if _, err := reconciler.reconcileWithDispatch(ctx, true); err != nil {
				t.Fatalf("reconcileWithDispatch() error = %v", err)
			}

			if err := loopCtx.Err(); err != nil {
				t.Fatalf("dispatch loop context error = %v, want nil", err)
			}
			if got := stream.subscriptions.startCount(consumer); got != 1 {
				t.Fatalf("dispatch starts = %d, want 1", got)
			}
		})
	}
}

type epochLookupStream struct {
	*fakeJetStream
	subscriptions *blockingStream

	mu         sync.Mutex
	infoErr    error
	returnsNil bool
}

func (s *epochLookupStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	s.mu.Lock()
	infoErr := s.infoErr
	returnsNil := s.returnsNil
	s.mu.Unlock()
	if infoErr != nil {
		return nil, infoErr
	}
	if returnsNil {
		return nil, nil
	}
	return s.fakeJetStream.StreamInfo(name, options...)
}

func (s *epochLookupStream) setStreamInfo(err error, returnsNil bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infoErr = err
	s.returnsNil = returnsNil
}

func (s *epochLookupStream) PullSubscribe(subject, consumer string, options ...nats.SubOpt) (PullSubscription, error) {
	return s.subscriptions.PullSubscribe(subject, consumer, options...)
}

type blockingStream struct {
	JetStream
	mu       sync.Mutex
	starts   map[string]int
	contexts map[string]chan context.Context
}

func newBlockingStream() *blockingStream {
	return &blockingStream{
		starts:   make(map[string]int),
		contexts: make(map[string]chan context.Context),
	}
}

func (s *blockingStream) PullSubscribe(_ string, consumer string, _ ...nats.SubOpt) (PullSubscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts[consumer]++
	if s.contexts[consumer] == nil {
		s.contexts[consumer] = make(chan context.Context, 8)
	}
	return &blockingSubscription{stream: s, consumer: consumer}, nil
}

func (s *blockingStream) startCount(consumer string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts[consumer]
}

func (s *blockingStream) waitContext(t *testing.T, consumer string) context.Context {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		contexts := s.contexts[consumer]
		s.mu.Unlock()
		if contexts != nil {
			select {
			case ctx := <-contexts:
				return ctx
			default:
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("consumer %q did not start fetching", consumer)
	return nil
}

type blockingSubscription struct {
	stream   *blockingStream
	consumer string
}

func (s *blockingSubscription) Fetch(_ int, options ...nats.PullOpt) ([]*nats.Msg, error) {
	var ctx context.Context
	for _, option := range options {
		if contextOption, ok := option.(nats.ContextOpt); ok {
			ctx = contextOption.Context
		}
	}
	if ctx == nil {
		return nil, errors.New("missing context")
	}
	s.stream.mu.Lock()
	s.stream.contexts[s.consumer] <- ctx
	s.stream.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (s *blockingSubscription) Unsubscribe() error {
	return nil
}

type delayedExitStream struct {
	JetStream
	subscription PullSubscription
}

func (s *delayedExitStream) PullSubscribe(string, string, ...nats.SubOpt) (PullSubscription, error) {
	return s.subscription, nil
}

type delayedExitSubscription struct {
	fetchStarted chan struct{}
	release      chan struct{}
	unsubscribed bool
}

func (s *delayedExitSubscription) Fetch(int, ...nats.PullOpt) ([]*nats.Msg, error) {
	close(s.fetchStarted)
	<-s.release
	return nil, context.Canceled
}

func (s *delayedExitSubscription) Unsubscribe() error {
	s.unsubscribed = true
	return nil
}

type failingStream struct {
	JetStream
	mu     sync.Mutex
	starts int
}

func (s *failingStream) PullSubscribe(string, string, ...nats.SubOpt) (PullSubscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts++
	return nil, errors.New("subscribe failed")
}

func (s *failingStream) startCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts
}
