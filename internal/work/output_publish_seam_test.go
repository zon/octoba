//go:build seam

package work

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
)

func TestExecutePublishesOneMessagePerFanoutItem(t *testing.T) {
	output := config.Output{Subject: "review.created", Fanout: true}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`[{"review":"one"},{"review":"two"}]`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{
			Namespace: "orders",
			Name:      "orders-created",
		},
		Source: Source{
			Stream:   "octoba",
			Epoch:    "2026-12-02T12:00:00Z",
			Sequence: 42,
		},
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(publisher.messages) != 2 {
		t.Fatalf("published %d messages, want 2", len(publisher.messages))
	}
	if got := string(publisher.messages[0].Data); got != `{"review":"one"}` {
		t.Errorf("first message data = %q, want the first array item", got)
	}
	if got := string(publisher.messages[1].Data); got != `{"review":"two"}` {
		t.Errorf("second message data = %q, want the second array item", got)
	}
	firstID := publisher.messages[0].Header.Get(nats.MsgIdHdr)
	secondID := publisher.messages[1].Header.Get(nats.MsgIdHdr)
	if firstID == "" || secondID == "" || firstID == secondID {
		t.Errorf("message IDs = %q and %q, want distinct IDs", firstID, secondID)
	}
	if len(plan.Outputs) != 2 {
		t.Errorf("outputs = %#v, want two published items", plan.Outputs)
	}
}

func TestExecuteFanoutDuplicateSuppression(t *testing.T) {
	output := config.Output{Subject: "review.created", Fanout: true}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`[{"review":"one"},{"review":"two"}]`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{Namespace: "orders", Name: "orders-created"},
		Source: Source{
			Stream:   "octoba",
			Epoch:    "2026-12-02T12:00:00Z",
			Sequence: 42,
		},
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}
	executor := &Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := executor.Execute(context.Background(), plan); err != nil {
			t.Fatalf("Execute() attempt %d error = %v", attempt, err)
		}
	}

	if publisher.publishes != 4 {
		t.Errorf("publish calls = %d, want four attempts", publisher.publishes)
	}
	if len(publisher.messages) != 2 {
		t.Fatalf("stored %d messages, want one per item", len(publisher.messages))
	}
}

func TestExecuteRejectsNonArrayFanoutOutput(t *testing.T) {
	output := config.Output{Subject: "review.created", Fanout: true}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`{"review":"one"}`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a fanout array failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "array") {
		t.Errorf("error = %q, want it to mention an array", err)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
	if len(plan.Outputs) != 0 {
		t.Errorf("outputs = %#v, want none", plan.Outputs)
	}
}

func TestExecuteRejectsInvalidOutput(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{
			name: "invalid JSON",
			data: []byte(`{"review":`),
		},
		{
			name: "invalid UTF-8",
			data: []byte{'{', '"', 'r', '"', ':', '"', 0xff, '"', '}'},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := config.Output{Subject: "review.created"}
			files := newFakeFilesystem()
			files.files[output.FilePath()] = tt.data
			publisher := &fakePublisher{}
			plan := &Plan{
				Config: Config{
					Command: []string{"run"},
					Out:     []config.Output{output},
				},
			}

			err := (&Executor{
				Filesystem: files,
				Runner:     &fakeRunner{},
				Publisher:  publisher,
			}).Execute(context.Background(), plan)
			if err == nil {
				t.Fatal("Execute() error = nil, want an invalid output failure")
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
			if len(plan.Outputs) != 0 {
				t.Errorf("outputs = %#v, want none", plan.Outputs)
			}
		})
	}
}

func TestExecuteRejectsOversizedOutput(t *testing.T) {
	output := config.Output{Subject: "review.created"}
	data := []byte(`{"review":"` + strings.Repeat("x", 100) + `"}`)
	files := newFakeFilesystem()
	files.files[output.FilePath()] = data
	publisher := &fakePublisher{}
	plan := &Plan{
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
		Settings: Settings{PayloadLimit: 50},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want an oversized output failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
	if len(plan.Outputs) != 0 {
		t.Errorf("outputs = %#v, want none", plan.Outputs)
	}
	if !strings.Contains(err.Error(), "payload") {
		t.Errorf("error = %q, want the payload limit", err)
	}
}

func TestExecutePublishOutageKeepsPublishedOutputs(t *testing.T) {
	first := config.Output{Subject: "review.created"}
	second := config.Output{Subject: "review.updated"}
	files := newFakeFilesystem()
	files.files[first.FilePath()] = []byte(`{"review":"created"}`)
	files.files[second.FilePath()] = []byte(`{"review":"updated"}`)
	publisher := &fakePublisher{errAt: 2, errAtErr: nats.ErrConnectionClosed}
	plan := &Plan{
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{first, second},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a publish failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if InputExitCode(err) {
		t.Error("publish outage was reported as an input failure")
	}
	if !errors.Is(err, nats.ErrConnectionClosed) {
		t.Errorf("error = %v, want the NATS failure", err)
	}
	if !strings.Contains(err.Error(), "NATS") {
		t.Errorf("error = %q, want it to name NATS", err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("stored %d outputs, want the first published output to stay", len(publisher.messages))
	}
	if publisher.messages[0].Subject != first.Subject {
		t.Errorf("published subject = %q, want %q", publisher.messages[0].Subject, first.Subject)
	}
	if len(plan.Outputs) != 1 || plan.Outputs[0].Subject != first.Subject {
		t.Errorf("outputs = %#v, want only the published output", plan.Outputs)
	}
}

func TestExecuteRetryPublishesOnlyMissingOutputs(t *testing.T) {
	first := config.Output{Subject: "review.created"}
	second := config.Output{Subject: "review.updated"}
	files := newFakeFilesystem()
	files.files[first.FilePath()] = []byte(`{"review":"created"}`)
	files.files[second.FilePath()] = []byte(`{"review":"updated"}`)
	publisher := &fakePublisher{errAt: 2, errAtErr: nats.ErrConnectionClosed}
	plan := &Plan{
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{first, second},
		},
	}
	executor := &Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}

	if err := executor.Execute(context.Background(), plan); err == nil {
		t.Fatal("Execute() first attempt error = nil, want a publish failure")
	}
	if len(publisher.messages) != 1 || publisher.messages[0].Subject != first.Subject {
		t.Fatalf("stored after the outage = %#v, want only %q", publisher.messages, first.Subject)
	}

	publisher.errAt = 0
	if err := executor.Execute(context.Background(), plan); err != nil {
		t.Fatalf("Execute() retry error = %v", err)
	}
	if len(publisher.messages) != 2 {
		t.Fatalf("stored after the retry = %d, want the first and the missing output", len(publisher.messages))
	}
	if publisher.messages[0].Subject != first.Subject || publisher.messages[1].Subject != second.Subject {
		t.Errorf("stored subjects = %q, %q, want %q, %q",
			publisher.messages[0].Subject,
			publisher.messages[1].Subject,
			first.Subject,
			second.Subject,
		)
	}
}

func TestExecuteOutputDuplicateSuppression(t *testing.T) {
	output := config.Output{Subject: "review.created"}
	data := []byte(`{"review":"created"}`)
	files := newFakeFilesystem()
	files.files[output.FilePath()] = data
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{
			Namespace: "orders",
			Name:      "orders-created",
		},
		Source: Source{
			Stream:   "octoba",
			Epoch:    "2026-12-02T12:00:00Z",
			Sequence: 42,
		},
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}
	executor := &Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := executor.Execute(context.Background(), plan); err != nil {
			t.Fatalf("Execute() attempt %d error = %v", attempt, err)
		}
	}

	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want two attempts", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("stored %d outputs, want the duplicate window to keep one", len(publisher.messages))
	}

	published := publisher.messages[0]
	if published.Subject != output.Subject {
		t.Errorf("published subject = %q, want %q", published.Subject, output.Subject)
	}
	if string(published.Data) != string(data) {
		t.Errorf("published data = %q, want %q", published.Data, data)
	}
	wantID := outputMessageID(plan.Source, plan.Args, output.Subject)
	if got := published.Header.Get(nats.MsgIdHdr); got != wantID {
		t.Errorf("Nats-Msg-Id = %q, want %q", got, wantID)
	}
}

type fakePublisher struct {
	mu         sync.Mutex
	err        error
	errAt      int
	errAtErr   error
	publishes  int
	messages   []*nats.Msg
	messageIDs map[string]struct{}
}

func (p *fakePublisher) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.publishes++
	if p.err != nil {
		return nil, p.err
	}
	if p.errAt != 0 && p.publishes == p.errAt {
		if p.errAtErr != nil {
			return nil, p.errAtErr
		}
		return nil, errors.New("publish failed")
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

func TestExecuteScheduleOutputDuplicateSuppression(t *testing.T) {
	output := config.Output{Subject: "review.created"}
	data := []byte(`{"review":"created"}`)
	files := newFakeFilesystem()
	files.files[output.FilePath()] = data
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{
			Run:       "weekday-report-4k2p9",
			Namespace: "orders",
			Name:      "weekday-report",
		},
		Config: Config{
			Cron:    "0 9 * * 1-5",
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}
	executor := &Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := executor.Execute(context.Background(), plan); err != nil {
			t.Fatalf("Execute() attempt %d error = %v", attempt, err)
		}
	}

	if publisher.publishes != 2 {
		t.Errorf("publish calls = %d, want two attempts", publisher.publishes)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("stored %d outputs, want the duplicate window to keep one", len(publisher.messages))
	}

	plan.Args.Run = "weekday-report-5m3q8"
	if err := executor.Execute(context.Background(), plan); err != nil {
		t.Fatalf("Execute() later run error = %v", err)
	}

	if publisher.publishes != 3 {
		t.Errorf("publish calls = %d, want three attempts", publisher.publishes)
	}
	if len(publisher.messages) != 2 {
		t.Fatalf("stored %d outputs, want a later run to publish again", len(publisher.messages))
	}
	if string(publisher.messages[1].Data) != string(data) {
		t.Errorf("later output data = %q, want %q", publisher.messages[1].Data, data)
	}
}
