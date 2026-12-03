//go:build seam

package work

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunWritesMessageInputs(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := &nats.RawStreamMsg{
		Subject: "orders.created",
		Data:    []byte(`{"order":123}`),
		Header: nats.Header{
			"Content-Type": {"application/json"},
			"Nats-Msg-Id":  {"abc"},
		},
	}
	jetstream := &fakeJetStream{
		message: message,
		info:    &nats.StreamInfo{Created: created},
	}
	files := newFakeFilesystem()
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:    "octoba",
		Epoch:     created.Format(time.RFC3339),
		Sequence:  42,
		Subject:   "orders.created",
		Namespace: "orders",
		Name:      "orders-created",
	}, Runtime{
		ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream:  jetstream,
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	body, ok := files.file(filepath.Join("/inputs", "body.json"))
	if !ok {
		t.Fatalf("body file was not written: %v", files.paths())
	}
	if string(body) != `{"order":123}` {
		t.Errorf("body = %q", body)
	}

	data, ok := files.file(filepath.Join("/inputs", "headers.json"))
	if !ok {
		t.Fatalf("headers file was not written: %v", files.paths())
	}
	var headers map[string][]string
	if err := json.Unmarshal(data, &headers); err != nil {
		t.Fatalf("decode headers JSON: %v\n%s", err, data)
	}
	if _, ok := headers["Nats-Msg-Id"]; ok {
		t.Errorf("headers = %v, want NATS headers omitted", headers)
	}
	if got := headers["Content-Type"]; len(got) != 1 || got[0] != "application/json" {
		t.Errorf("Content-Type = %v", got)
	}
	if jetstream.getStream != "octoba" || jetstream.getSequence != 42 {
		t.Errorf("GetMsg(%q, %d), want octoba, 42", jetstream.getStream, jetstream.getSequence)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command in the input step", runner.calls)
	}
}

func TestRunInputFailuresExitThree(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		message *nats.RawStreamMsg
		getErr  error
		info    *nats.StreamInfo
		infoErr error
		epoch   string
	}{
		{
			name:   "message is gone",
			getErr: errors.New("message not found"),
			info:   &nats.StreamInfo{Created: created},
			epoch:  created.Format(time.RFC3339),
		},
		{
			name:  "no message returned",
			info:  &nats.StreamInfo{Created: created},
			epoch: created.Format(time.RFC3339),
		},
		{
			name:   "fetch fails",
			getErr: errors.New("NATS unavailable"),
			info:   &nats.StreamInfo{Created: created},
			epoch:  created.Format(time.RFC3339),
		},
		{
			name:    "stream info fails",
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			infoErr: errors.New("stream unavailable"),
			epoch:   created.Format(time.RFC3339),
		},
		{
			name:    "epoch differs",
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
			epoch:   "2026-12-01T09:00:00Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			jetstream := &fakeJetStream{
				message: tt.message,
				getErr:  tt.getErr,
				info:    tt.info,
				infoErr: tt.infoErr,
			}
			files := newFakeFilesystem()
			runner := &fakeRunner{}

			err := Run(context.Background(), Args{
				Stream:   "octoba",
				Epoch:    tt.epoch,
				Sequence: 42,
				Subject:  "orders.created",
			}, Runtime{
				ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
				InputDir:   "/inputs",
				Getenv:     workEnvironment(),
				Filesystem: files,
				JetStream:  jetstream,
				Clock:      fakeClock{now: created},
				Runner:     runner,
				Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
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
			if files.writes != 0 {
				t.Errorf("wrote %d files, want no inputs", files.writes)
			}
			if runner.calls != 0 {
				t.Errorf("runner calls = %d, want no command", runner.calls)
			}
		})
	}
}

func TestRunInputWriteFailureIsNotExitThree(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	files := newFakeFilesystem()
	files.err = errors.New("disk full")

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:  fakeClock{now: created},
		Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a write failure")
	}
	if InputExitCode(err) {
		t.Error("write failure was reported as an input failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
}

func workEnvironment() func(string) string {
	values := map[string]string{
		bootstrap.EnvNATSURL:        "nats://nats.octoba.svc:4222",
		bootstrap.EnvNATSAuth:       "basic",
		bootstrap.EnvNATSTLS:        "false",
		bootstrap.EnvNATSStream:     "octoba",
		bootstrap.EnvNATSMaxPayload: "1Mi",
	}
	return func(name string) string { return values[name] }
}

type fakeJetStream struct {
	message     *nats.RawStreamMsg
	getErr      error
	info        *nats.StreamInfo
	infoErr     error
	getStream   string
	getSequence uint64
}

func (f *fakeJetStream) GetMsg(stream string, sequence uint64, options ...nats.JSOpt) (*nats.RawStreamMsg, error) {
	f.getStream = stream
	f.getSequence = sequence
	return f.message, f.getErr
}

func (f *fakeJetStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return f.info, f.infoErr
}

type fakeFilesystem struct {
	files  map[string][]byte
	writes int
	err    error
}

func newFakeFilesystem() *fakeFilesystem {
	return &fakeFilesystem{files: make(map[string][]byte)}
}

func (f *fakeFilesystem) ReadFile(name string) ([]byte, error) {
	data, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return data, nil
}

func (f *fakeFilesystem) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if f.err != nil {
		return f.err
	}
	f.files[name] = append([]byte(nil), data...)
	f.writes++
	return nil
}

func (f *fakeFilesystem) file(name string) ([]byte, bool) {
	data, ok := f.files[name]
	return data, ok
}

func (f *fakeFilesystem) paths() []string {
	paths := make([]string, 0, len(f.files))
	for path := range f.files {
		paths = append(paths, path)
	}
	return paths
}

type fakeClock struct {
	now time.Time
}

func (f fakeClock) Now() time.Time { return f.now }

type fakeRunner struct {
	calls int
}

func (f *fakeRunner) Run(ctx context.Context, command Command) error {
	f.calls++
	return nil
}
