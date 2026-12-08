package controller

import (
	"context"
	"errors"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/dispatcher"
)

func (s *DispatchService) runLoop(ctx context.Context, consumer string, config dispatcher.Config) {
	subscription, err := s.Messages.PullSubscribe("", consumer, nats.Bind(s.StreamName, consumer))
	if err != nil {
		s.logf("controller: consumer %q: pull subscribe: %v", consumer, err)
		return
	}
	defer func() {
		if err := subscription.Unsubscribe(); err != nil && !errors.Is(err, nats.ErrBadSubscription) {
			s.logf("controller: consumer %q: unsubscribe: %v", consumer, err)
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
			s.logf("controller: consumer %q: fetch: %v", consumer, err)
			return
		}
		for _, message := range messages {
			s.handleMessage(ctx, config, message)
		}
	}
}

func (s *DispatchService) handleMessage(ctx context.Context, config dispatcher.Config, message *nats.Msg) {
	metadata, err := message.Metadata()
	if err != nil {
		s.logf("controller: message %q: metadata: %v", message.Subject, err)
		s.nak(message, 1)
		return
	}

	result, err := s.dispatchMessage(ctx, config, dispatcher.Message{
		Subject:   message.Subject,
		Sequence:  metadata.Sequence.Stream,
		Timestamp: metadata.Timestamp,
		Delivery:  int(metadata.NumDelivered),
		Data:      message.Data,
		Headers:   message.Header,
	})
	if err != nil {
		s.logf("controller: message %q at sequence %d: %v", message.Subject, metadata.Sequence.Stream, err)
	}
	if !result.Acknowledged {
		s.nak(message, int(metadata.NumDelivered))
		return
	}
	if err := message.Ack(); err != nil {
		s.logf("controller: message %q at sequence %d: acknowledge: %v", message.Subject, metadata.Sequence.Stream, err)
	}
}

func (s *DispatchService) dispatchMessage(
	ctx context.Context,
	config dispatcher.Config,
	message dispatcher.Message,
) (dispatcher.DispatchResult, error) {
	return dispatcher.Dispatch(ctx, s.Workflows, s.StreamName, config, message, dispatcher.DispatchOptions{
		Attempts:    s.Attempts,
		Timeout:     s.Timeout,
		Now:         s.now(),
		DeadLetters: s.DeadLetters,
		Metrics:     s.Metrics,
	})
}

func (s *DispatchService) nak(message *nats.Msg, attempt int) {
	if err := message.NakWithDelay(dispatcher.NakDelay(attempt)); err != nil {
		s.logf("controller: message %q: nak: %v", message.Subject, err)
	}
}

func (s *DispatchService) logf(format string, values ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, values...)
	}
}
