package work

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	// DeadLetterPhaseInput is the dead-letter phase for input failures.
	DeadLetterPhaseInput = "input"

	// DeadLetterPhaseWork is the dead-letter phase for work failures.
	DeadLetterPhaseWork = "work"

	deadLetterMessageKind  = "dead-letter"
	deadLetterHeaderPrefix = "Octoba-"
	deadLetterBodyMissing  = "Octoba-Body-Missing"
)

// DeadLetterFailure holds the failed attempt values.
type DeadLetterFailure struct {
	Phase     string `json:"phase"`
	Workflow  string `json:"workflow"`
	Namespace string `json:"namespace"`
	Attempt   int    `json:"attempt"`
	Error     string `json:"error"`
	Time      string `json:"time"`
	Schedule  string `json:"schedule,omitempty"`
	Run       string `json:"run,omitempty"`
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

// DeadLetterEnvelope is the JSON carried by a dead letter. A schedule omits the
// source message.
type DeadLetterEnvelope struct {
	Failure DeadLetterFailure `json:"failure"`
	Message *DeadLetterSource `json:"message,omitempty"`
}

func publishWorkDeadLetter(ctx context.Context, publisher MessagePublisher, plan *Plan, failure error, now time.Time) error {
	if plan == nil || plan.Config.DeadLetter == nil {
		return nil
	}
	if failedAttempt(plan.Args) < attemptLimit(plan.Config) {
		return nil
	}

	failed := newDeadLetterFailure(DeadLetterPhaseWork, plan.Args, failure, now)
	if plan.Args.Run != "" {
		failed.Schedule = plan.Config.Cron
		message := renderScheduleDeadLetter(plan.Config.DeadLetter.Subject, failed, plan.Settings.PayloadLimit)
		return publishDeadLetter(ctx, publisher, message)
	}

	source := deadLetterSource(plan.Source, plan.Args)
	message := renderWorkDeadLetter(plan.Config.DeadLetter.Subject, failed, source, plan.Settings.PayloadLimit, false)
	return publishDeadLetter(ctx, publisher, message)
}

func publishInputDeadLetter(ctx context.Context, publisher MessagePublisher, clock Clock, work Config, args Args, source Source, failure error) error {
	if work.DeadLetter == nil {
		return nil
	}
	if !InputExitCode(failure) && failedAttempt(args) < attemptLimit(work) {
		return nil
	}

	now := time.Now()
	if clock != nil {
		now = clock.Now()
	}
	failed := newDeadLetterFailure(DeadLetterPhaseInput, args, failure, now)
	message := renderWorkDeadLetter(work.DeadLetter.Subject, failed, deadLetterSource(source, args), 0, true)
	return publishDeadLetter(ctx, publisher, message)
}

func renderWorkDeadLetter(subject string, failed DeadLetterFailure, source DeadLetterSource, payloadLimit int64, bodyMissing bool) *nats.Msg {
	if bodyMissing || !json.Valid(source.Body) {
		source.Body = nil
	}

	envelope := DeadLetterEnvelope{Failure: failed, Message: &source}
	data, _ := json.Marshal(envelope)
	headerOnly := len(source.Body) == 0 || (payloadLimit > 0 && int64(len(data)) > payloadLimit)
	if headerOnly {
		data = nil
	}

	headers := sourceHeaders(source.Headers)
	for key := range headers {
		if strings.HasPrefix(strings.ToLower(key), strings.ToLower(deadLetterHeaderPrefix)) {
			delete(headers, key)
		}
	}
	setDeadLetterHeaders(headers, failed, source)
	if headerOnly {
		headers.Set(deadLetterBodyMissing, "true")
	}
	headers.Set(nats.MsgIdHdr, deadLetterMessageID(failed, source))

	return &nats.Msg{
		Subject: subject,
		Header:  headers,
		Data:    data,
	}
}

func renderScheduleDeadLetter(subject string, failed DeadLetterFailure, payloadLimit int64) *nats.Msg {
	envelope := DeadLetterEnvelope{Failure: failed}
	data, _ := json.Marshal(envelope)
	headerOnly := payloadLimit > 0 && int64(len(data)) > payloadLimit
	if headerOnly {
		data = nil
	}

	headers := make(nats.Header)
	setScheduleDeadLetterHeaders(headers, failed)
	if headerOnly {
		headers.Set(deadLetterBodyMissing, "true")
	}
	headers.Set(nats.MsgIdHdr, deadLetterMessageID(failed, DeadLetterSource{}))

	return &nats.Msg{
		Subject: subject,
		Header:  headers,
		Data:    data,
	}
}

func publishDeadLetter(ctx context.Context, publisher MessagePublisher, message *nats.Msg) error {
	if publisher == nil {
		return fmt.Errorf("publish dead letter to %q: publisher is nil", message.Subject)
	}
	if _, err := publisher.PublishMsg(message, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish dead letter to %q: %w", message.Subject, err)
	}
	return nil
}

func setDeadLetterHeaders(headers nats.Header, failed DeadLetterFailure, source DeadLetterSource) {
	headers.Set(deadLetterHeaderPrefix+"Phase", failed.Phase)
	headers.Set(deadLetterHeaderPrefix+"Workflow", failed.Workflow)
	headers.Set(deadLetterHeaderPrefix+"Namespace", failed.Namespace)
	headers.Set(deadLetterHeaderPrefix+"Attempt", strconv.Itoa(failed.Attempt))
	headers.Set(deadLetterHeaderPrefix+"Error", failed.Error)
	headers.Set(deadLetterHeaderPrefix+"Time", failed.Time)
	headers.Set(deadLetterHeaderPrefix+"Stream", source.Stream)
	headers.Set(deadLetterHeaderPrefix+"Epoch", source.Epoch)
	headers.Set(deadLetterHeaderPrefix+"Sequence", strconv.FormatUint(source.Sequence, 10))
	headers.Set(deadLetterHeaderPrefix+"Subject", source.Subject)
}

func setScheduleDeadLetterHeaders(headers nats.Header, failed DeadLetterFailure) {
	headers.Set(deadLetterHeaderPrefix+"Phase", failed.Phase)
	headers.Set(deadLetterHeaderPrefix+"Workflow", failed.Workflow)
	headers.Set(deadLetterHeaderPrefix+"Namespace", failed.Namespace)
	headers.Set(deadLetterHeaderPrefix+"Attempt", strconv.Itoa(failed.Attempt))
	headers.Set(deadLetterHeaderPrefix+"Error", failed.Error)
	headers.Set(deadLetterHeaderPrefix+"Time", failed.Time)
	headers.Set(deadLetterHeaderPrefix+"Schedule", failed.Schedule)
	headers.Set(deadLetterHeaderPrefix+"Run", failed.Run)
}

func deadLetterMessageID(failed DeadLetterFailure, source DeadLetterSource) string {
	if failed.Run != "" {
		return messageID(deadLetterMessageKind, failed.Run, failed.Namespace, failed.Workflow, failed.Phase)
	}

	return messageID(
		deadLetterMessageKind,
		source.Stream,
		source.Epoch,
		strconv.FormatUint(source.Sequence, 10),
		failed.Namespace,
		failed.Workflow,
		failed.Phase,
	)
}

func deadLetterSource(source Source, args Args) DeadLetterSource {
	stream := source.Stream
	if stream == "" {
		stream = args.Stream
	}
	epoch := source.Epoch
	if epoch == "" {
		epoch = args.Epoch
	}
	sequence := source.Sequence
	if sequence == 0 {
		sequence = args.Sequence
	}
	subject := source.Subject
	if subject == "" {
		subject = args.Subject
	}

	return DeadLetterSource{
		Stream:   stream,
		Epoch:    epoch,
		Sequence: sequence,
		Subject:  subject,
		Headers:  sourceHeaders(source.Headers),
		Body:     append(json.RawMessage(nil), source.Body...),
	}
}

func newDeadLetterFailure(phase string, args Args, failure error, now time.Time) DeadLetterFailure {
	return DeadLetterFailure{
		Phase:     phase,
		Workflow:  args.Name,
		Namespace: args.Namespace,
		Attempt:   failedAttempt(args),
		Error:     deadLetterErrorText(failure),
		Time:      deadLetterTime(now),
		Run:       args.Run,
	}
}

func failedAttempt(args Args) int {
	attempt := args.Retry + 1
	if attempt < 1 {
		return 1
	}
	return attempt
}

func attemptLimit(work Config) int {
	if work.Attempts > 0 {
		return work.Attempts
	}
	if work.DeadLetter != nil && work.DeadLetter.Attempts > 0 {
		return work.DeadLetter.Attempts
	}
	return 1
}

func deadLetterErrorText(err error) string {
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
