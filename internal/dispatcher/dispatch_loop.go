package dispatcher

import (
	"context"
	"errors"
	"reflect"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
)

type runningDispatch struct {
	cancel context.CancelFunc
	config Config
	done   chan struct{}
}

func (r *Reconciler) restartDispatch(ctx context.Context, configMaps []*corev1.ConfigMap) {
	r.dispatchLifecycleMu.Lock()
	defer r.dispatchLifecycleMu.Unlock()

	stream, ok := r.Stream.(MessageStream)
	if !ok || r.Workflows == nil {
		r.stopDispatchLocked()
		return
	}

	desired := make(map[string]Config, len(configMaps))
	for _, configMap := range configMaps {
		config, err := readConfig(configMap)
		if err != nil {
			continue
		}
		consumer, err := ConsumerName(configMap)
		if err != nil {
			continue
		}
		desired[consumer] = config
	}

	r.dispatchMu.Lock()
	if r.dispatchLoops == nil {
		r.dispatchLoops = make(map[string]*runningDispatch, len(desired))
	}
	var stopping []*runningDispatch
	for consumer, running := range r.dispatchLoops {
		config, wanted := desired[consumer]
		if wanted && reflect.DeepEqual(running.config, config) {
			continue
		}
		delete(r.dispatchLoops, consumer)
		stopping = append(stopping, running)
	}
	r.dispatchMu.Unlock()

	stopDispatchLoops(stopping)

	r.dispatchMu.Lock()
	defer r.dispatchMu.Unlock()
	for consumer, config := range desired {
		if _, running := r.dispatchLoops[consumer]; running {
			continue
		}
		loopCtx, cancel := context.WithCancel(ctx)
		entry := &runningDispatch{cancel: cancel, config: config, done: make(chan struct{})}
		r.dispatchLoops[consumer] = entry
		go func() {
			defer close(entry.done)
			defer entry.cancel()
			defer r.clearDispatch(consumer, entry)
			r.dispatchLoop(loopCtx, stream, consumer, config)
		}()
	}
}

func (r *Reconciler) clearDispatch(consumer string, entry *runningDispatch) {
	r.dispatchMu.Lock()
	defer r.dispatchMu.Unlock()
	if r.dispatchLoops[consumer] == entry {
		delete(r.dispatchLoops, consumer)
	}
}

func (r *Reconciler) stopDispatch() {
	r.dispatchLifecycleMu.Lock()
	defer r.dispatchLifecycleMu.Unlock()
	r.stopDispatchLocked()
}

func (r *Reconciler) stopDispatchLocked() {
	r.dispatchMu.Lock()
	stopping := make([]*runningDispatch, 0, len(r.dispatchLoops))
	for _, running := range r.dispatchLoops {
		stopping = append(stopping, running)
	}
	r.dispatchLoops = nil
	r.dispatchMu.Unlock()

	stopDispatchLoops(stopping)
}

func stopDispatchLoops(stopping []*runningDispatch) {
	for _, running := range stopping {
		running.cancel()
	}
	for _, running := range stopping {
		<-running.done
	}
}

func (r *Reconciler) dispatchLoop(
	ctx context.Context,
	stream MessageStream,
	consumer string,
	config Config,
) {
	subscription, err := stream.PullSubscribe("", consumer, nats.Bind(r.StreamName, consumer))
	if err != nil {
		r.logf("dispatcher: consumer %q: pull subscribe: %v", consumer, err)
		return
	}
	defer func() {
		if err := subscription.Unsubscribe(); err != nil && !errors.Is(err, nats.ErrBadSubscription) {
			r.logf("dispatcher: consumer %q: unsubscribe: %v", consumer, err)
		}
	}()

	for {
		messages, err := subscription.Fetch(1, nats.Context(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, nats.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			r.logf("dispatcher: consumer %q: fetch: %v", consumer, err)
			return
		}
		for _, message := range messages {
			r.handleMessage(ctx, config, message)
		}
	}
}

func (r *Reconciler) handleMessage(ctx context.Context, config Config, message *nats.Msg) {
	metadata, err := message.Metadata()
	if err != nil {
		r.logf("dispatcher: message %q: metadata: %v", message.Subject, err)
		r.nak(message, 1)
		return
	}

	result, err := r.dispatchMessage(ctx, config, Message{
		Subject:   message.Subject,
		Sequence:  metadata.Sequence.Stream,
		Timestamp: metadata.Timestamp,
		Delivery:  int(metadata.NumDelivered),
		Data:      message.Data,
		Headers:   message.Header,
	})
	if err != nil {
		r.logf("dispatcher: message %q at sequence %d: %v", message.Subject, metadata.Sequence.Stream, err)
	}
	if !result.Acknowledged {
		r.nak(message, int(metadata.NumDelivered))
		return
	}
	if err := message.Ack(); err != nil {
		r.logf("dispatcher: message %q at sequence %d: acknowledge: %v", message.Subject, metadata.Sequence.Stream, err)
	}
}

func (r *Reconciler) dispatchMessage(ctx context.Context, config Config, message Message) (DispatchResult, error) {
	return Dispatch(ctx, r.Workflows, r.StreamName, config, message, DispatchOptions{
		Attempts:    r.Settings.DispatchAttempts,
		Timeout:     r.Settings.DispatchTimeout,
		Now:         r.now(),
		DeadLetters: r.DeadLetters,
		Metrics:     r.Metrics,
	})
}

func (r *Reconciler) nak(message *nats.Msg, attempt int) {
	if err := message.NakWithDelay(NakDelay(attempt)); err != nil {
		r.logf("dispatcher: message %q: nak: %v", message.Subject, err)
	}
}
