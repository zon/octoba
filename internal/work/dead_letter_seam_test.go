//go:build seam

package work

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var deadLetterNow = time.Date(2026, 12, 2, 13, 19, 0, 0, time.UTC)

func TestExecutePublishesDeadLetterOnlyOnLastAttempt(t *testing.T) {
	tests := []struct {
		name     string
		retry    int
		attempts int
		want     int
	}{
		{
			name:     "first attempt",
			retry:    0,
			attempts: 2,
			want:     0,
		},
		{
			name:     "last attempt",
			retry:    1,
			attempts: 2,
			want:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakePublisher{}
			plan := newDeadLetterPlan(tt.attempts, tt.retry)

			err := (&Executor{
				Filesystem: newFakeFilesystem(),
				Clock:      fakeClock{now: deadLetterNow},
				Runner:     &fakeRunner{err: &CommandFailure{Code: 7}},
				Publisher:  publisher,
			}).Execute(context.Background(), plan)
			if err == nil {
				t.Fatal("Execute() error = nil, want a command failure")
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			if len(publisher.messages) != tt.want {
				t.Fatalf("published %d dead letters, want %d", len(publisher.messages), tt.want)
			}
			if tt.want == 0 {
				return
			}

			published := publisher.messages[0]
			if got := published.Header.Get(deadLetterHeaderPrefix + "Attempt"); got != "2" {
				t.Errorf("Octoba-Attempt = %q, want the failed attempt 2", got)
			}
		})
	}
}

func TestExecuteScheduleDeadLetterOnlyOnLastAttempt(t *testing.T) {
	tests := []struct {
		name     string
		retry    int
		attempts int
		want     int
	}{
		{
			name:     "first attempt",
			retry:    0,
			attempts: 3,
			want:     0,
		},
		{
			name:     "middle attempt",
			retry:    1,
			attempts: 3,
			want:     0,
		},
		{
			name:     "last attempt",
			retry:    2,
			attempts: 3,
			want:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakePublisher{}
			plan := newScheduleDeadLetterPlan(tt.attempts, tt.retry)

			err := (&Executor{
				Filesystem: newFakeFilesystem(),
				Clock:      fakeClock{now: deadLetterNow},
				Runner:     &fakeRunner{err: &CommandFailure{Code: 7}},
				Publisher:  publisher,
			}).Execute(context.Background(), plan)
			if err == nil {
				t.Fatal("Execute() error = nil, want a command failure")
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			if len(publisher.messages) != tt.want {
				t.Fatalf("published %d dead letters, want %d", len(publisher.messages), tt.want)
			}
			if tt.want == 0 {
				return
			}

			published := publisher.messages[0]
			if got := published.Header.Get(deadLetterHeaderPrefix + "Attempt"); got != "3" {
				t.Errorf("Octoba-Attempt = %q, want the failed attempt 3", got)
			}
		})
	}
}

func TestExecuteScheduleDeadLetterEnvelopeAndHeaders(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newScheduleDeadLetterPlan(2, 1)

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 9}},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}

	published := publisher.messages[0]
	if published.Subject != "schedule.failed" {
		t.Errorf("dead-letter subject = %q, want schedule.failed", published.Subject)
	}

	var envelope DeadLetterEnvelope
	if err := json.Unmarshal(published.Data, &envelope); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, published.Data)
	}
	if envelope.Message != nil {
		t.Errorf("message = %+v, want no source message", envelope.Message)
	}
	if envelope.Failure.Phase != DeadLetterPhaseWork {
		t.Errorf("phase = %q, want work", envelope.Failure.Phase)
	}
	if envelope.Failure.Workflow != "weekday-report" || envelope.Failure.Namespace != "orders" {
		t.Errorf("failure = %+v, want weekday-report in orders", envelope.Failure)
	}
	if envelope.Failure.Schedule != "0 9 * * 1-5" || envelope.Failure.Run != "weekday-report-4k2p9" {
		t.Errorf("failure schedule/run = %q/%q", envelope.Failure.Schedule, envelope.Failure.Run)
	}
	if envelope.Failure.Attempt != 2 {
		t.Errorf("attempt = %d, want the failed attempt 2", envelope.Failure.Attempt)
	}
	if !strings.Contains(envelope.Failure.Error, "9") {
		t.Errorf("error = %q, want the command exit code", envelope.Failure.Error)
	}
	if envelope.Failure.Time != deadLetterNow.Format(time.RFC3339) {
		t.Errorf("time = %q, want %q", envelope.Failure.Time, deadLetterNow.Format(time.RFC3339))
	}

	for _, header := range []string{"Phase", "Workflow", "Namespace", "Attempt", "Error", "Time", "Schedule", "Run"} {
		if published.Header.Get(deadLetterHeaderPrefix+header) == "" {
			t.Errorf("%s%s is empty", deadLetterHeaderPrefix, header)
		}
	}
	for _, header := range []string{"Stream", "Epoch", "Sequence", "Subject"} {
		if got := published.Header.Get(deadLetterHeaderPrefix + header); got != "" {
			t.Errorf("%s%s = %q, want no source header", deadLetterHeaderPrefix, header, got)
		}
	}
	if got, want := published.Header.Get(nats.MsgIdHdr), deadLetterMessageID(envelope.Failure, DeadLetterSource{}); got != want {
		t.Errorf("Nats-Msg-Id = %q, want %q", got, want)
	}
}

func TestExecuteScheduleDeadLetterDuplicateSuppression(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newScheduleDeadLetterPlan(1, 0)
	executor := &Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := executor.Execute(context.Background(), plan); err == nil {
			t.Fatalf("Execute() attempt %d error = nil, want a command failure", attempt)
		}
	}

	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want two attempts", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("stored %d dead letters, want the duplicate window to keep one", len(publisher.messages))
	}
}

func TestExecuteDeadLetterEnvelopeAndHeaders(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 9}},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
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
		t.Fatalf("decode envelope: %v\n%s", err, published.Data)
	}
	if envelope.Failure.Phase != DeadLetterPhaseWork {
		t.Errorf("phase = %q, want work", envelope.Failure.Phase)
	}
	if envelope.Failure.Workflow != "orders-created" || envelope.Failure.Namespace != "orders" {
		t.Errorf("failure = %+v, want orders-created in orders", envelope.Failure)
	}
	if envelope.Failure.Attempt != 1 {
		t.Errorf("attempt = %d, want the failed attempt 1", envelope.Failure.Attempt)
	}
	if !strings.Contains(envelope.Failure.Error, "9") {
		t.Errorf("error = %q, want the command exit code", envelope.Failure.Error)
	}
	if envelope.Failure.Time != deadLetterNow.Format(time.RFC3339) {
		t.Errorf("time = %q, want %q", envelope.Failure.Time, deadLetterNow.Format(time.RFC3339))
	}
	if envelope.Message.Stream != "octoba" || envelope.Message.Epoch != plan.Args.Epoch {
		t.Errorf("message stream/epoch = %q/%q", envelope.Message.Stream, envelope.Message.Epoch)
	}
	if envelope.Message.Sequence != 42 || envelope.Message.Subject != "orders.created" {
		t.Errorf("message sequence/subject = %d/%q", envelope.Message.Sequence, envelope.Message.Subject)
	}
	if string(envelope.Message.Body) != `{"order":123}` {
		t.Errorf("body = %s, want the source JSON", envelope.Message.Body)
	}
	if len(envelope.Message.Headers) != 2 || envelope.Message.Headers.Get("content-type") != "application/json" || envelope.Message.Headers.Get("X-Trace") != "trace-1" {
		t.Errorf("source headers = %v, want content-type and X-Trace without Nats-*", envelope.Message.Headers)
	}

	if published.Header.Get(deadLetterHeaderPrefix+"Phase") != DeadLetterPhaseWork {
		t.Errorf("Octoba-Phase = %q", published.Header.Get(deadLetterHeaderPrefix+"Phase"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Workflow") != "orders-created" {
		t.Errorf("Octoba-Workflow = %q", published.Header.Get(deadLetterHeaderPrefix+"Workflow"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Namespace") != "orders" {
		t.Errorf("Octoba-Namespace = %q", published.Header.Get(deadLetterHeaderPrefix+"Namespace"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Attempt") != "1" {
		t.Errorf("Octoba-Attempt = %q, want 1", published.Header.Get(deadLetterHeaderPrefix+"Attempt"))
	}
	if !strings.Contains(published.Header.Get(deadLetterHeaderPrefix+"Error"), "9") {
		t.Errorf("Octoba-Error = %q", published.Header.Get(deadLetterHeaderPrefix+"Error"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Time") != deadLetterNow.Format(time.RFC3339) {
		t.Errorf("Octoba-Time = %q", published.Header.Get(deadLetterHeaderPrefix+"Time"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Stream") != "octoba" || published.Header.Get(deadLetterHeaderPrefix+"Epoch") != plan.Args.Epoch {
		t.Errorf("Octoba stream/epoch = %q/%q", published.Header.Get(deadLetterHeaderPrefix+"Stream"), published.Header.Get(deadLetterHeaderPrefix+"Epoch"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Sequence") != "42" || published.Header.Get(deadLetterHeaderPrefix+"Subject") != "orders.created" {
		t.Errorf("Octoba sequence/subject = %q/%q", published.Header.Get(deadLetterHeaderPrefix+"Sequence"), published.Header.Get(deadLetterHeaderPrefix+"Subject"))
	}
	if published.Header.Get("X-Trace") != "trace-1" || published.Header.Get("Nats-Msg-Id") == "abc" {
		t.Errorf("published headers = %v, want source headers without Nats-*", published.Header)
	}
	if got := published.Header.Get(deadLetterBodyMissing); got != "" {
		t.Errorf("%s = %q, want an envelope body", deadLetterBodyMissing, got)
	}
	if got, want := published.Header.Get(nats.MsgIdHdr), deadLetterMessageID(envelope.Failure, *envelope.Message); got != want {
		t.Errorf("Nats-Msg-Id = %q, want %q", got, want)
	}
}

func TestExecuteDeadLetterAfterInputWriteFailure(t *testing.T) {
	publisher := &fakePublisher{}
	files := newFakeFilesystem()
	files.err = errors.New("disk full")
	plan := newDeadLetterPlan(1, 0)
	plan.Inputs = []Input{{Path: "/inputs/body.json", Data: []byte(`{"order":123}`)}}

	err := (&Executor{
		Filesystem: files,
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want an input write failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}
	if !strings.Contains(publisher.messages[0].Header.Get(deadLetterHeaderPrefix+"Error"), "write input file") {
		t.Errorf("Octoba-Error = %q, want the input write failure", publisher.messages[0].Header.Get(deadLetterHeaderPrefix+"Error"))
	}
}

func TestExecuteDeadLetterStripsPropagatedDeadLetterHeaders(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	plan.Source.Headers.Set(deadLetterBodyMissing, "true")
	plan.Source.Headers.Set(deadLetterHeaderPrefix+"Spoofed", "value")
	plan.Source.Headers.Set("octoba-lower", "value")

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}

	published := publisher.messages[0]
	if len(published.Data) == 0 {
		t.Fatal("body = empty, want the envelope body")
	}
	if got := published.Header.Get(deadLetterBodyMissing); got != "" {
		t.Errorf("%s = %q, want the propagated header stripped", deadLetterBodyMissing, got)
	}
	for key := range published.Header {
		lower := strings.ToLower(key)
		if lower == strings.ToLower(deadLetterHeaderPrefix+"Spoofed") || lower == "octoba-lower" {
			t.Errorf("propagated header %q = %q, want it stripped", key, published.Header[key])
		}
	}
	if published.Header.Get("X-Trace") != "trace-1" {
		t.Errorf("X-Trace = %q, want the source header propagated", published.Header.Get("X-Trace"))
	}
}

func TestExecuteDeadLetterAfterOutputFailure(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	plan.Config.Out = []config.Output{{Subject: "review.created"}}

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want an output failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}
	if !strings.Contains(publisher.messages[0].Header.Get(deadLetterHeaderPrefix+"Error"), "does not exist") {
		t.Errorf("Octoba-Error = %q, want the output failure", publisher.messages[0].Header.Get(deadLetterHeaderPrefix+"Error"))
	}
}

func TestExecuteDeadLetterHeaderOnlyForInvalidBody(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	plan.Source.Body = []byte("not json")

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseWork)
}

func TestExecuteDeadLetterHeaderOnlyForOversizedEnvelope(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	plan.Source.Body = []byte(`{"order":"` + strings.Repeat("x", 100) + `"}`)
	plan.Settings.PayloadLimit = 50

	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseWork)
}

func TestRunDeadLetterHeaderOnlyWhenSourceFetchFails(t *testing.T) {
	publisher := &fakePublisher{}
	runner := &fakeRunner{}

	err := Run(context.Background(), deadLetterArgs(), Runtime{
		ConfigPath: writeConfig(t, deadLetterConfig()),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			getErr: errors.New("message not found"),
			info:   &nats.StreamInfo{Created: deadLetterNow},
		},
		Clock:     fakeClock{now: deadLetterNow},
		Runner:    runner,
		Publisher: publisher,
		Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input failure")
	}
	if !InputExitCode(err) {
		t.Fatalf("Run() error = %T, want an input failure", err)
	}
	if code := ExitCode(err); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseInput)
	if got := publisher.messages[0].Header.Get(deadLetterHeaderPrefix + "Attempt"); got != "1" {
		t.Errorf("Octoba-Attempt = %q, want the failed attempt 1", got)
	}
}

func TestRunTransientFetchFailureDeadLettersOnlyOnLastAttempt(t *testing.T) {
	tests := []struct {
		name  string
		retry int
		want  int
	}{
		{
			name:  "first attempt",
			retry: 0,
			want:  0,
		},
		{
			name:  "last attempt",
			retry: 1,
			want:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakePublisher{}
			runner := &fakeRunner{}
			args := deadLetterArgs()
			args.Retry = tt.retry

			err := Run(context.Background(), args, Runtime{
				ConfigPath: writeConfig(t, deadLetterConfig()),
				InputDir:   "/inputs",
				Getenv:     workEnvironment(),
				Filesystem: newFakeFilesystem(),
				JetStream: &fakeJetStream{
					getErr: nats.ErrConnectionClosed,
					info:   &nats.StreamInfo{Created: deadLetterNow},
				},
				Clock:     fakeClock{now: deadLetterNow},
				Runner:    runner,
				Publisher: publisher,
				Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
			})
			if err == nil {
				t.Fatal("Run() error = nil, want a NATS outage failure")
			}
			if InputExitCode(err) {
				t.Fatalf("Run() error = %T, want a retryable NATS outage", err)
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			if runner.calls != 0 {
				t.Errorf("runner calls = %d, want no command", runner.calls)
			}
			if len(publisher.messages) != tt.want {
				t.Fatalf("published %d dead letters, want %d", len(publisher.messages), tt.want)
			}
			if tt.want == 0 {
				return
			}
			assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseInput)
			if got := publisher.messages[0].Header.Get(deadLetterHeaderPrefix + "Attempt"); got != "2" {
				t.Errorf("Octoba-Attempt = %q, want the failed attempt 2", got)
			}
		})
	}
}

func TestRunDeadLetterHeaderOnlyWhenEpochDiffers(t *testing.T) {
	publisher := &fakePublisher{}
	runner := &fakeRunner{}
	args := deadLetterArgs()
	args.Epoch = "2026-12-01T09:00:00Z"

	err := Run(context.Background(), args, Runtime{
		ConfigPath: writeConfig(t, deadLetterConfig()),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{
				Subject: "orders.created",
				Data:    []byte(`{"order":123}`),
			},
			info: &nats.StreamInfo{Created: deadLetterNow},
		},
		Clock:     fakeClock{now: deadLetterNow},
		Runner:    runner,
		Publisher: publisher,
		Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input failure")
	}
	if !InputExitCode(err) {
		t.Fatalf("Run() error = %T, want an input failure", err)
	}
	if code := ExitCode(err); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseInput)
	if got := publisher.messages[0].Header.Get(deadLetterHeaderPrefix + "Epoch"); got != args.Epoch {
		t.Errorf("Octoba-Epoch = %q, want %q", got, args.Epoch)
	}
}

func TestRunInputSchemaFailurePublishesHeaderOnlyDeadLetter(t *testing.T) {
	publisher := &fakePublisher{}
	files := newFakeFilesystem()
	runner := &fakeRunner{}
	args := deadLetterArgs()
	args.Epoch = deadLetterNow.Format(time.RFC3339)

	err := Run(context.Background(), args, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
attempts: 2
input:
  schema: order
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
deadLetter:
  subject: orders.failed
  attempts: 2
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{
				Subject: "orders.created",
				Data:    []byte(`{"id":123}`),
				Header:  nats.Header{"Content-Type": {"application/json"}},
			},
			info: &nats.StreamInfo{Created: deadLetterNow},
		},
		Clock:     fakeClock{now: deadLetterNow},
		Runner:    runner,
		Publisher: publisher,
		Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input schema failure")
	}
	if !InputExitCode(err) {
		t.Fatalf("Run() error = %T, want an input failure", err)
	}
	if code := ExitCode(err); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	for _, text := range []string{"orders-created", "orders.created", "order", "/id"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error = %q, want it to contain %q", err, text)
		}
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseInput)
}

func TestRunInputSchemaFailureWithoutDeadLetterPublishesNothing(t *testing.T) {
	publisher := &fakePublisher{}
	files := newFakeFilesystem()
	runner := &fakeRunner{}
	args := deadLetterArgs()
	args.Epoch = deadLetterNow.Format(time.RFC3339)

	err := Run(context.Background(), args, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
attempts: 1
input:
  schema: order
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{
				Subject: "orders.created",
				Data:    []byte(`{"id":123}`),
			},
			info: &nats.StreamInfo{Created: deadLetterNow},
		},
		Clock:     fakeClock{now: deadLetterNow},
		Runner:    runner,
		Publisher: publisher,
		Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input schema failure")
	}
	if code := ExitCode(err); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	if len(publisher.messages) != 0 {
		t.Errorf("published %d dead letters, want none", len(publisher.messages))
	}
}

func TestRunNonJSONBodyWithInputSchemaPublishesHeaderOnlyDeadLetter(t *testing.T) {
	publisher := &fakePublisher{}
	files := newFakeFilesystem()
	runner := &fakeRunner{}
	args := deadLetterArgs()
	args.Epoch = deadLetterNow.Format(time.RFC3339)

	err := Run(context.Background(), args, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
attempts: 1
input:
  schema: order
schemas:
  order:
    type: object
    required: [id]
deadLetter:
  subject: orders.failed
  attempts: 1
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{
				Subject: "orders.created",
				Data:    []byte(`not json`),
			},
			info: &nats.StreamInfo{Created: deadLetterNow},
		},
		Clock:     fakeClock{now: deadLetterNow},
		Runner:    runner,
		Publisher: publisher,
		Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input schema failure")
	}
	if !InputExitCode(err) {
		t.Fatalf("Run() error = %T, want an input failure", err)
	}
	if code := ExitCode(err); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	for _, text := range []string{"orders-created", "orders.created", "order", "not valid JSON"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error = %q, want it to contain %q", err, text)
		}
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	assertHeaderOnlyDeadLetter(t, publisher, "orders.failed", DeadLetterPhaseInput)
}

func TestRunScheduleNeverChecksInputSchema(t *testing.T) {
	publisher := &fakePublisher{}
	files := newFakeFilesystem()
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
	}, Runtime{
		ConfigPath: writeConfig(t, `
cron: "0 9 * * 1-5"
command: [run]
attempts: 1
input:
  schema: order
schemas:
  order:
    type: object
    required: [id]
deadLetter:
  subject: schedule.failed
  attempts: 1
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream:  &fakeJetStream{},
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     runner,
		Publisher:  publisher,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v, want the schedule to skip the input schema", err)
	}
	if code := ExitCode(err); code != 0 {
		t.Errorf("ExitCode() = %d, want 0", code)
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 1 {
		t.Errorf("runner calls = %d, want one command", runner.calls)
	}
	if len(publisher.messages) != 0 {
		t.Errorf("published %d messages, want none", len(publisher.messages))
	}
}

func TestExecuteDeadLetterDuplicateSuppression(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	executor := &Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := executor.Execute(context.Background(), plan); err == nil {
			t.Fatalf("Execute() attempt %d error = nil, want a command failure", attempt)
		}
	}

	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want two attempts", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("stored %d dead letters, want the duplicate window to keep one", len(publisher.messages))
	}
}

func TestInputAndWorkDeadLettersHaveDistinctMessageIDs(t *testing.T) {
	publisher := &fakePublisher{}
	plan := newDeadLetterPlan(1, 0)
	ctx := context.Background()

	if err := publishInputDeadLetter(ctx, publisher, fakeClock{now: deadLetterNow}, plan.Config, plan.Args, plan.Source, errors.New("invalid input")); err != nil {
		t.Fatalf("publishInputDeadLetter() error = %v", err)
	}
	err := (&Executor{
		Filesystem: newFakeFilesystem(),
		Clock:      fakeClock{now: deadLetterNow},
		Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
		Publisher:  publisher,
	}).Execute(ctx, plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	if len(publisher.messages) != 2 {
		t.Fatalf("stored %d dead letters, want one input and one work dead letter", len(publisher.messages))
	}
	for i, want := range []string{DeadLetterPhaseInput, DeadLetterPhaseWork} {
		if got := publisher.messages[i].Header.Get(deadLetterHeaderPrefix + "Phase"); got != want {
			t.Errorf("dead letter %d phase = %q, want %q", i, got, want)
		}
	}
}

func TestPublishNothingWithoutDeadLetter(t *testing.T) {
	t.Run("command failure", func(t *testing.T) {
		publisher := &fakePublisher{}
		plan := newDeadLetterPlan(1, 0)
		plan.Config.DeadLetter = nil

		err := (&Executor{
			Filesystem: newFakeFilesystem(),
			Clock:      fakeClock{now: deadLetterNow},
			Runner:     &fakeRunner{err: &CommandFailure{Code: 1}},
			Publisher:  publisher,
		}).Execute(context.Background(), plan)
		if err == nil {
			t.Fatal("Execute() error = nil, want a command failure")
		}
		if len(publisher.messages) != 0 {
			t.Errorf("published %d dead letters, want none", len(publisher.messages))
		}
	})

	t.Run("input failure", func(t *testing.T) {
		publisher := &fakePublisher{}

		err := Run(context.Background(), deadLetterArgs(), Runtime{
			ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
			InputDir:   "/inputs",
			Getenv:     workEnvironment(),
			Filesystem: newFakeFilesystem(),
			JetStream: &fakeJetStream{
				getErr: errors.New("message not found"),
				info:   &nats.StreamInfo{Created: deadLetterNow},
			},
			Clock:     fakeClock{now: deadLetterNow},
			Runner:    &fakeRunner{},
			Publisher: publisher,
			Secret:    &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
		})
		if err == nil {
			t.Fatal("Run() error = nil, want an input failure")
		}
		if len(publisher.messages) != 0 {
			t.Errorf("published %d dead letters, want none", len(publisher.messages))
		}
	})
}

func newScheduleDeadLetterPlan(attempts, retry int) *Plan {
	return &Plan{
		Args: Args{
			Run:       "weekday-report-4k2p9",
			Namespace: "orders",
			Name:      "weekday-report",
			Retry:     retry,
		},
		Config: Config{
			Cron:       "0 9 * * 1-5",
			Command:    []string{"run"},
			DeadLetter: &config.DeadLetter{Subject: "schedule.failed", Attempts: attempts},
			Attempts:   attempts,
		},
		Settings: Settings{PayloadLimit: 1 << 20},
	}
}

func newDeadLetterPlan(attempts, retry int) *Plan {
	args := deadLetterArgs()
	args.Retry = retry
	return &Plan{
		Args: args,
		Source: Source{
			Stream:   "octoba",
			Epoch:    args.Epoch,
			Subject:  "orders.created",
			Sequence: 42,
			Headers: nats.Header{
				"content-type": {"application/json"},
				"X-Trace":      {"trace-1"},
				"Nats-Msg-Id":  {"abc"},
			},
			Body: []byte(`{"order":123}`),
		},
		Config: Config{
			Command:    []string{"run"},
			DeadLetter: &config.DeadLetter{Subject: "orders.failed", Attempts: attempts},
			Attempts:   attempts,
		},
		Settings: Settings{PayloadLimit: 1 << 20},
	}
}

func deadLetterArgs() Args {
	return Args{
		Stream:    "octoba",
		Epoch:     "2026-12-02T12:00:00Z",
		Sequence:  42,
		Subject:   "orders.created",
		Namespace: "orders",
		Name:      "orders-created",
	}
}

func deadLetterConfig() string {
	return `
command: [run]
attempts: 2
deadLetter:
  subject: orders.failed
  attempts: 2
`
}

func assertHeaderOnlyDeadLetter(t *testing.T, publisher *fakePublisher, subject, phase string) {
	t.Helper()

	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}
	published := publisher.messages[0]
	if published.Subject != subject {
		t.Errorf("dead-letter subject = %q, want %q", published.Subject, subject)
	}
	if len(published.Data) != 0 {
		t.Errorf("body = %s, want a header-only failure", published.Data)
	}
	if got := published.Header.Get(deadLetterBodyMissing); got != "true" {
		t.Errorf("%s = %q, want true", deadLetterBodyMissing, got)
	}
	if got := published.Header.Get(deadLetterHeaderPrefix + "Phase"); got != phase {
		t.Errorf("Octoba-Phase = %q, want %q", got, phase)
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Subject") != "orders.created" {
		t.Errorf("Octoba-Subject = %q, want orders.created", published.Header.Get(deadLetterHeaderPrefix+"Subject"))
	}
	if published.Header.Get(deadLetterHeaderPrefix+"Sequence") != "42" {
		t.Errorf("Octoba-Sequence = %q, want 42", published.Header.Get(deadLetterHeaderPrefix+"Sequence"))
	}
}
