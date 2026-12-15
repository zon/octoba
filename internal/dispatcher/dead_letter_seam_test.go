//go:build seam

package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestDispatchDeadLetterEnvelopeAndHeaders(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeMessagePublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
		Data:      []byte(`{"order":123}`),
		Headers: nats.Header{
			"content-type":        {"application/json"},
			"X-Trace":             {"trace-1"},
			"Nats-Stream":         {"octoba"},
			"Octoba-Body-Missing": {"true"},
			"octoba-phase":        {"work"},
		},
	}
	deadLetter := DispatchDeadLetter{
		Config:    config,
		Stream:    "octoba",
		Message:   message,
		Workflow:  "orders-created",
		Namespace: "orders",
		Attempt:   2,
	}

	result, err := Dispatch(context.Background(), workflows, "octoba", config, message, DispatchOptions{
		Attempts: 2,
		Timeout:  time.Hour,
		Now:      now,
		DeadLetters: &NATSDeadLetterPublisher{
			Publisher:    publisher,
			PayloadLimit: 1 << 20,
		},
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the dead letter")
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}

	published := publisher.messages[0]
	if published.Subject != "orders.failed" {
		t.Errorf("dead-letter subject = %q, want orders.failed", published.Subject)
	}
	var envelope DeadLetterEnvelope
	if err := json.Unmarshal(published.Data, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if envelope.Failure.Phase != DeadLetterPhaseDispatch {
		t.Errorf("phase = %q, want dispatch", envelope.Failure.Phase)
	}
	if envelope.Failure.Workflow != "orders-created" || envelope.Failure.Namespace != "orders" {
		t.Errorf("failure = %+v, want orders-created in orders", envelope.Failure)
	}
	if envelope.Failure.Attempt != 2 {
		t.Errorf("attempt = %d, want the capped delivery count 2", envelope.Failure.Attempt)
	}
	if !strings.Contains(envelope.Failure.Error, "create failed") {
		t.Errorf("error = %q, want the dispatch failure", envelope.Failure.Error)
	}
	if envelope.Failure.Time != now.Format(time.RFC3339) {
		t.Errorf("time = %q, want %q", envelope.Failure.Time, now.Format(time.RFC3339))
	}
	if envelope.Message.Stream != "octoba" || envelope.Message.Epoch != config.Epoch {
		t.Errorf("message stream/epoch = %q/%q", envelope.Message.Stream, envelope.Message.Epoch)
	}
	if envelope.Message.Sequence != 42 || envelope.Message.Subject != "orders.created" {
		t.Errorf("message sequence/subject = %d/%q", envelope.Message.Sequence, envelope.Message.Subject)
	}
	if string(envelope.Message.Body) != `{"order":123}` {
		t.Errorf("body = %s, want the source JSON", envelope.Message.Body)
	}
	if len(envelope.Message.Headers) != 4 || envelope.Message.Headers.Get("content-type") != "application/json" || envelope.Message.Headers.Get("X-Trace") != "trace-1" {
		t.Errorf("source headers = %v, want content-type and X-Trace without Nats-*", envelope.Message.Headers)
	}
	if envelope.Message.Headers["Octoba-Body-Missing"][0] != "true" || envelope.Message.Headers["octoba-phase"][0] != "work" {
		t.Errorf("source headers = %v, want the original Octoba-* headers", envelope.Message.Headers)
	}
	if published.Header.Get("Octoba-Phase") != DeadLetterPhaseDispatch {
		t.Errorf("Octoba-Phase = %q", published.Header.Get("Octoba-Phase"))
	}
	if published.Header.Get("Octoba-Workflow") != "orders-created" {
		t.Errorf("Octoba-Workflow = %q", published.Header.Get("Octoba-Workflow"))
	}
	if published.Header.Get("Octoba-Namespace") != "orders" {
		t.Errorf("Octoba-Namespace = %q", published.Header.Get("Octoba-Namespace"))
	}
	if published.Header.Get("Octoba-Attempt") != "2" {
		t.Errorf("Octoba-Attempt = %q, want 2", published.Header.Get("Octoba-Attempt"))
	}
	if !strings.Contains(published.Header.Get("Octoba-Error"), "create failed") {
		t.Errorf("Octoba-Error = %q", published.Header.Get("Octoba-Error"))
	}
	if published.Header.Get("Octoba-Time") != now.Format(time.RFC3339) {
		t.Errorf("Octoba-Time = %q", published.Header.Get("Octoba-Time"))
	}
	if published.Header.Get("Octoba-Stream") != "octoba" || published.Header.Get("Octoba-Epoch") != config.Epoch {
		t.Errorf("Octoba stream/epoch = %q/%q", published.Header.Get("Octoba-Stream"), published.Header.Get("Octoba-Epoch"))
	}
	if published.Header.Get("Octoba-Sequence") != "42" || published.Header.Get("Octoba-Subject") != "orders.created" {
		t.Errorf("Octoba sequence/subject = %q/%q", published.Header.Get("Octoba-Sequence"), published.Header.Get("Octoba-Subject"))
	}
	if published.Header.Get("X-Trace") != "trace-1" || published.Header.Get("Nats-Stream") != "" {
		t.Errorf("published headers = %v, want source headers without Nats-*", published.Header)
	}
	if published.Header.Get("Octoba-Body-Missing") != "" {
		t.Errorf("published headers = %v, want source Octoba-* headers removed", published.Header)
	}
	if got := published.Header.Get(nats.MsgIdHdr); got != dispatchDeadLetterID(deadLetter) {
		t.Errorf("Nats-Msg-Id = %q, want the deterministic source id", got)
	}
}

func TestDispatchDeadLetterHeaderOnlyFailure(t *testing.T) {
	tests := []struct {
		name         string
		data         []byte
		payloadLimit int64
	}{
		{
			name:         "non-JSON body",
			data:         []byte("not json"),
			payloadLimit: 1 << 20,
		},
		{
			name:         "envelope over the payload limit",
			data:         []byte(`{"order":"` + strings.Repeat("x", 100) + `"}`),
			payloadLimit: 50,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
			workflows := newFakeWorkflowCreator()
			workflows.failures["orders-created"] = errors.New("create failed")
			publisher := &fakeMessagePublisher{}
			now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			message := Message{
				Subject:   "orders.created",
				Sequence:  42,
				Timestamp: now.Add(-time.Minute),
				Delivery:  1,
				Data:      tt.data,
			}

			_, err := Dispatch(context.Background(), workflows, "octoba", config, message, DispatchOptions{
				Attempts: 1,
				Timeout:  time.Hour,
				Now:      now,
				DeadLetters: &NATSDeadLetterPublisher{
					Publisher:    publisher,
					PayloadLimit: tt.payloadLimit,
				},
			})
			if err != nil {
				t.Fatalf("Dispatch() error = %v", err)
			}
			if len(publisher.messages) != 1 {
				t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
			}

			published := publisher.messages[0]
			if len(published.Data) != 0 {
				t.Errorf("body = %s, want a header-only failure", published.Data)
			}
			if published.Header.Get(deadLetterHeaderPrefix+"Subject") != "orders.created" || published.Header.Get(deadLetterHeaderPrefix+"Sequence") != "42" {
				t.Errorf("source headers = %v, want the subject and sequence", published.Header)
			}
			if published.Header.Get(deadLetterBodyMissing) != "true" {
				t.Errorf("%s = %q, want true", deadLetterBodyMissing, published.Header.Get(deadLetterBodyMissing))
			}
		})
	}
}

func TestDispatchDeadLetterDuplicateSuppression(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeMessagePublisher{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
		Data:      []byte(`{"order":123}`),
	}
	options := DispatchOptions{
		Attempts: 2,
		Timeout:  time.Hour,
		Now:      now,
		DeadLetters: &NATSDeadLetterPublisher{
			Publisher:    publisher,
			PayloadLimit: 1 << 20,
		},
	}

	for range 2 {
		result, err := Dispatch(context.Background(), workflows, "octoba", config, message, options)
		if err != nil {
			t.Fatalf("Dispatch() error = %v", err)
		}
		if !result.Acknowledged {
			t.Error("message was not acknowledged")
		}
	}
	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want the retry to attempt both", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Errorf("stored %d dead letters, want the duplicate window to keep one", len(publisher.messages))
	}
}

func TestDispatchDeadLetterPublishFailureRetries(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeMessagePublisher{err: errors.New("publish failed")}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
		Data:      []byte(`{"order":123}`),
	}
	options := DispatchOptions{
		Attempts: 2,
		Timeout:  time.Hour,
		Now:      now,
		DeadLetters: &NATSDeadLetterPublisher{
			Publisher:    publisher,
			PayloadLimit: 1 << 20,
		},
	}

	result, err := Dispatch(context.Background(), workflows, "octoba", config, message, options)
	if err == nil {
		t.Fatal("Dispatch() error = nil, want the publish failure")
	}
	if result.Acknowledged {
		t.Error("message was acknowledged after the dead-letter publish failed")
	}

	publisher.err = nil
	result, err = Dispatch(context.Background(), workflows, "octoba", config, message, options)
	if err != nil {
		t.Fatalf("retry Dispatch() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the publish retry")
	}
	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want the retry to publish again", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Errorf("stored %d dead letters, want 1", len(publisher.messages))
	}
}

func TestDispatchDeadLetterTimeoutAcknowledgesFailedPublish(t *testing.T) {
	config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
	workflows := newFakeWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	publisher := &fakeMessagePublisher{err: errors.New("publish failed")}
	metrics := &fakeDispatchMetrics{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-2 * time.Hour),
		Delivery:  2,
		Data:      []byte(`{"order":123}`),
	}, DispatchOptions{
		Attempts: 5,
		Timeout:  time.Hour,
		Now:      now,
		DeadLetters: &NATSDeadLetterPublisher{
			Publisher:    publisher,
			PayloadLimit: 1 << 20,
		},
		Metrics: metrics,
	})
	if err == nil || !strings.Contains(err.Error(), "publish failed") {
		t.Fatalf("Dispatch() error = %v, want the publish failure", err)
	}
	if !result.Acknowledged {
		t.Error("timed-out message was not acknowledged after the publish failed")
	}
	if len(result.Resolved) != 0 {
		t.Errorf("resolved = %v, want no resolved workflows", result.Resolved)
	}
	if !slices.Equal(result.DeadLetterFailed, []string{"orders-created"}) {
		t.Errorf("dead-letter failed = %v, want [orders-created]", result.DeadLetterFailed)
	}
	if len(metrics.deadLetterFailed) != 1 || metrics.deadLetterFailed[0] != "orders-created" {
		t.Errorf("dead-letter failed metrics = %v, want [orders-created]", metrics.deadLetterFailed)
	}
	if publisher.publishes != 1 {
		t.Errorf("publish calls = %d, want one failed attempt", publisher.publishes)
	}
	if len(publisher.messages) != 0 {
		t.Errorf("stored %d dead letters, want none", len(publisher.messages))
	}
}

func TestDispatchDeadLetterTimeoutReportsFailureWithoutMetrics(t *testing.T) {
	tests := []struct {
		name        string
		deadLetters DeadLetterPublisher
		wantError   string
	}{
		{
			name:        "publish failed",
			deadLetters: &fakeDeadLetterPublisher{err: errors.New("publish failed")},
			wantError:   "publish failed",
		},
		{
			name:        "nil publisher",
			deadLetters: nil,
			wantError:   "publisher is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := dispatchConfig(t, `
epoch: "2026-12-02T12:00:00Z"
workflows:
  orders-created:
    namespace: orders
    deadLetter: orders.failed
    patterns:
      orders.created: 1
`)
			workflows := newFakeWorkflowCreator()
			workflows.failures["orders-created"] = errors.New("create failed")
			now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

			result, err := Dispatch(context.Background(), workflows, "octoba", config, Message{
				Subject:   "orders.created",
				Sequence:  42,
				Timestamp: now.Add(-2 * time.Hour),
				Delivery:  1,
			}, DispatchOptions{
				Attempts:    5,
				Timeout:     time.Hour,
				Now:         now,
				DeadLetters: tt.deadLetters,
			})
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("Dispatch() error = %v, want %q", err, tt.wantError)
			}
			if !result.Acknowledged {
				t.Error("timed-out message was not acknowledged after the dead letter failed")
			}
			if len(result.Resolved) != 0 {
				t.Errorf("resolved = %v, want no resolved workflows", result.Resolved)
			}
			if !slices.Equal(result.DeadLetterFailed, []string{"orders-created"}) {
				t.Errorf("dead-letter failed = %v, want [orders-created]", result.DeadLetterFailed)
			}
		})
	}
}

type fakeMessagePublisher struct {
	mu         sync.Mutex
	err        error
	publishes  int
	messages   []*nats.Msg
	messageIDs map[string]struct{}
}

func (p *fakeMessagePublisher) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.publishes++
	if p.err != nil {
		return nil, p.err
	}
	if p.messageIDs == nil {
		p.messageIDs = make(map[string]struct{})
	}
	id := message.Header.Get(nats.MsgIdHdr)
	if _, exists := p.messageIDs[id]; exists {
		return &nats.PubAck{Duplicate: true}, nil
	}
	p.messageIDs[id] = struct{}{}
	p.messages = append(p.messages, message)
	return &nats.PubAck{Stream: "octoba", Sequence: uint64(len(p.messages))}, nil
}
