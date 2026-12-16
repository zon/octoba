package dispatcher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	// DeadLetterPhaseDispatch is the dead-letter phase for dispatch failures.
	DeadLetterPhaseDispatch = "dispatch"

	deadLetterMessageKind      = "dead-letter"
	deadLetterHeaderPrefix     = "Octoba-"
	deadLetterBodyMissing      = "Octoba-Body-Missing"
	deadLetterErrorHeaderLimit = 1024
)

// DeadLetterFailure holds the failed attempt values.
type DeadLetterFailure struct {
	Phase     string `json:"phase"`
	Workflow  string `json:"workflow"`
	Namespace string `json:"namespace"`
	Attempt   int    `json:"attempt"`
	Error     string `json:"error"`
	Time      string `json:"time"`
}

// DeadLetterSource holds the source message in a dead letter.
type DeadLetterSource struct {
	Stream   string          `json:"stream"`
	Epoch    string          `json:"epoch"`
	Sequence uint64          `json:"sequence"`
	Subject  string          `json:"subject"`
	Headers  nats.Header     `json:"headers"`
	Body     json.RawMessage `json:"body,omitempty"`
}

// DeadLetterEnvelope is the JSON carried by a dead letter.
type DeadLetterEnvelope struct {
	Failure DeadLetterFailure `json:"failure"`
	Message DeadLetterSource  `json:"message"`
}

// NATSDeadLetterPublisher publishes dead letters through JetStream.
type NATSDeadLetterPublisher struct {
	Publisher    MessagePublisher
	PayloadLimit int64
}

// PublishDispatchDeadLetter publishes the dispatch dead letter.
func (p *NATSDeadLetterPublisher) PublishDispatchDeadLetter(ctx context.Context, deadLetter DispatchDeadLetter) error {
	if p == nil || p.Publisher == nil {
		return fmt.Errorf("publish dispatch dead letter: publisher is nil")
	}

	subject := deadLetter.Config.Workflows[deadLetter.Workflow].DeadLetter
	if subject == "" {
		return fmt.Errorf("publish dispatch dead letter for %q: subject is empty", deadLetter.Workflow)
	}

	message := RenderDispatchDeadLetter(deadLetter, p.PayloadLimit)
	if _, err := p.Publisher.PublishMsg(message, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish dispatch dead letter to %q: %w", subject, err)
	}
	return nil
}

// RenderDispatchDeadLetter builds the dead letter message and its headers.
func RenderDispatchDeadLetter(deadLetter DispatchDeadLetter, payloadLimit int64) *nats.Msg {
	headers := sourceHeaders(deadLetter.Message.Headers)
	body := json.RawMessage(nil)
	if json.Valid(deadLetter.Message.Data) {
		body = json.RawMessage(deadLetter.Message.Data)
	}

	failure := DeadLetterFailure{
		Phase:     DeadLetterPhaseDispatch,
		Workflow:  deadLetter.Workflow,
		Namespace: deadLetter.Namespace,
		Attempt:   deadLetter.Attempt,
		Error:     deadLetterErrorMessage(deadLetter.Error),
		Time:      deadLetterTime(deadLetter.Time),
	}
	source := DeadLetterSource{
		Stream:   deadLetter.Stream,
		Epoch:    deadLetter.Config.Epoch,
		Sequence: deadLetter.Message.Sequence,
		Subject:  deadLetter.Message.Subject,
		Headers:  headers,
		Body:     body,
	}
	envelope := DeadLetterEnvelope{Failure: failure, Message: source}
	data, _ := json.Marshal(envelope)

	headerOnly := body == nil || (payloadLimit > 0 && int64(len(data)) > payloadLimit)
	if headerOnly {
		data = nil
	}

	reservedPrefix := strings.ToLower(deadLetterHeaderPrefix)
	messageHeaders := nats.Header{}
	for key, values := range headers {
		if strings.HasPrefix(strings.ToLower(key), reservedPrefix) {
			continue
		}
		messageHeaders[key] = append([]string(nil), values...)
	}
	setDeadLetterHeaders(messageHeaders, failure, source)
	if headerOnly {
		messageHeaders.Set(deadLetterBodyMissing, "true")
	}
	messageHeaders.Set(nats.MsgIdHdr, dispatchDeadLetterID(deadLetter))

	return &nats.Msg{
		Subject: deadLetter.Config.Workflows[deadLetter.Workflow].DeadLetter,
		Header:  messageHeaders,
		Data:    data,
	}
}

func sourceHeaders(headers nats.Header) nats.Header {
	source := make(nats.Header, len(headers))
	for key, values := range headers {
		if strings.HasPrefix(strings.ToLower(key), "nats-") {
			continue
		}
		source[key] = append([]string(nil), values...)
	}
	return source
}

func setDeadLetterHeaders(headers nats.Header, failure DeadLetterFailure, source DeadLetterSource) {
	headers.Set(deadLetterHeaderPrefix+"Phase", failure.Phase)
	headers.Set(deadLetterHeaderPrefix+"Workflow", failure.Workflow)
	headers.Set(deadLetterHeaderPrefix+"Namespace", failure.Namespace)
	headers.Set(deadLetterHeaderPrefix+"Attempt", strconv.Itoa(failure.Attempt))
	headers.Set(deadLetterHeaderPrefix+"Error", deadLetterHeaderValue(failure.Error))
	headers.Set(deadLetterHeaderPrefix+"Time", failure.Time)
	headers.Set(deadLetterHeaderPrefix+"Stream", source.Stream)
	headers.Set(deadLetterHeaderPrefix+"Epoch", source.Epoch)
	headers.Set(deadLetterHeaderPrefix+"Sequence", strconv.FormatUint(source.Sequence, 10))
	headers.Set(deadLetterHeaderPrefix+"Subject", source.Subject)
}

func deadLetterHeaderValue(value string) string {
	value = strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
	if len(value) > deadLetterErrorHeaderLimit {
		value = value[:deadLetterErrorHeaderLimit]
	}
	return value
}

func dispatchDeadLetterID(deadLetter DispatchDeadLetter) string {
	value := strings.Join([]string{
		deadLetterMessageKind,
		deadLetter.Stream,
		deadLetter.Config.Epoch,
		strconv.FormatUint(deadLetter.Message.Sequence, 10),
		deadLetter.Namespace,
		deadLetter.Workflow,
		DeadLetterPhaseDispatch,
	}, "\x00")
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func deadLetterErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func deadLetterTime(value time.Time) string {
	if value.IsZero() {
		value = time.Now()
	}
	return value.UTC().Format(time.RFC3339)
}
