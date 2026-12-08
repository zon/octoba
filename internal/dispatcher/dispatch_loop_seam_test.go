//go:build seam

package dispatcher

import (
	"context"
	"errors"
	"testing"

	"github.com/nats-io/nats.go"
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
