package dispatcher

import (
	"context"
	"errors"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
)

func (r *Reconciler) restartDispatch(ctx context.Context, configMaps []*corev1.ConfigMap) {
	r.stopDispatch()

	stream, ok := r.Stream.(MessageStream)
	if !ok || r.Workflows == nil {
		return
	}

	r.dispatchMu.Lock()
	defer r.dispatchMu.Unlock()
	r.dispatchCancels = make(map[string]context.CancelFunc, len(configMaps))
	for _, configMap := range configMaps {
		config, err := readConfig(configMap)
		if err != nil {
			continue
		}
		consumer, err := ConsumerName(configMap)
		if err != nil {
			continue
		}
		loopCtx, cancel := context.WithCancel(ctx)
		r.dispatchCancels[consumer] = cancel
		r.dispatchLoops.Add(1)
		go func() {
			defer r.dispatchLoops.Done()
			r.dispatchLoop(loopCtx, stream, consumer, config)
		}()
	}
}

func (r *Reconciler) stopDispatch() {
	r.dispatchMu.Lock()
	defer r.dispatchMu.Unlock()
	for _, cancel := range r.dispatchCancels {
		cancel()
	}
	r.dispatchCancels = nil
	r.dispatchLoops.Wait()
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
