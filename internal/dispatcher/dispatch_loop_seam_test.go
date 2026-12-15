//go:build seam

package dispatcher

import (
	"context"
	"errors"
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
	subscription := &blockingSubscription{
		fetchStarted: make(chan struct{}),
		release:      make(chan struct{}),
	}
	stream := &blockingStream{subscription: subscription}
	reconciler := &Reconciler{StreamName: "octoba", Stream: stream, Workflows: noopWorkflows{}}
	configMap := testConfigMap("ns", "orders", "epoch: test\n")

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

type blockingStream struct {
	JetStream
	subscription PullSubscription
}

func (s *blockingStream) PullSubscribe(string, string, ...nats.SubOpt) (PullSubscription, error) {
	return s.subscription, nil
}

type blockingSubscription struct {
	fetchStarted chan struct{}
	release      chan struct{}
	unsubscribed bool
}

func (s *blockingSubscription) Fetch(int, ...nats.PullOpt) ([]*nats.Msg, error) {
	close(s.fetchStarted)
	<-s.release
	return nil, context.Canceled
}

func (s *blockingSubscription) Unsubscribe() error {
	s.unsubscribed = true
	return nil
}

type noopWorkflows struct{}

func (noopWorkflows) CreateWorkflow(context.Context, Workflow) error {
	return nil
}
