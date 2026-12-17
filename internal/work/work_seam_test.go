//go:build seam

package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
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
	if runner.calls != 1 {
		t.Errorf("runner calls = %d, want one command", runner.calls)
	}
}

func TestRunWaitsForNATSAtStartupThenExitsOne(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	environment := workEnvironment()
	getenv := func(name string) string {
		if name == bootstrap.EnvNATSURL {
			return "nats://" + address
		}
		return environment(name)
	}

	started := time.Now()
	err = Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    "2026-12-02T12:00:00Z",
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath:     writeConfig(t, "command: [run]\nattempts: 1\n"),
		Getenv:         getenv,
		Secret:         &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
		ConnectTimeout: 100 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want context.DeadlineExceeded", err)
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "NATS") || !strings.Contains(err.Error(), "nats://"+address) {
		t.Errorf("error = %q, want it to name NATS and the server", err)
	}
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond {
		t.Errorf("Run() stopped after %s, want it to wait for NATS", elapsed)
	} else if elapsed > 2*time.Second {
		t.Errorf("Run() took %s, want it to stop at the timeout", elapsed)
	}
}

func TestRunSourceOutageExitsOne(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		message *nats.RawStreamMsg
		getErr  error
		infoErr error
	}{
		{
			name:   "fetch message",
			getErr: nats.ErrConnectionClosed,
		},
		{
			name:    "read stream",
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			infoErr: nats.ErrTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := newFakeFilesystem()
			runner := &fakeRunner{}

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
					message: tt.message,
					getErr:  tt.getErr,
					info:    &nats.StreamInfo{Created: created},
					infoErr: tt.infoErr,
				},
				Clock:  fakeClock{now: created},
				Runner: runner,
				Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
			})
			if err == nil {
				t.Fatal("Run() error = nil, want a NATS outage failure")
			}
			if InputExitCode(err) {
				t.Errorf("Run() error = %T, want a step failure for a NATS outage", err)
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			if !strings.Contains(err.Error(), "NATS") {
				t.Errorf("error = %q, want it to name NATS", err)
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

func TestRunScheduleSkipsSourceAndMapping(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	jetstream := &fakeJetStream{}
	files := newFakeFilesystem()
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     1,
	}, Runtime{
		ConfigPath: writeConfig(t, `
cron: "0 9 * * 1-5"
command: [run, "{{body.order}}"]
args: ["{{header.tenant}}"]
attempts: 1
`),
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

	if jetstream.getStream != "" || jetstream.getSequence != 0 {
		t.Errorf("fetched %q/%d, want no source message", jetstream.getStream, jetstream.getSequence)
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want one command", runner.calls)
	}
	command := runner.commands[0]
	if got := strings.Join(command.Args, " "); got != "{{body.order}} {{header.tenant}}" {
		t.Errorf("command args = %q, want unresolved input mappings", got)
	}
}

func TestRunScheduleCommandFailurePublishesDeadLetter(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	jetstream := &fakeJetStream{}
	files := newFakeFilesystem()
	runner := &fakeRunner{err: &CommandFailure{Code: 7}}
	publisher := &fakePublisher{}

	err := Run(context.Background(), Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     1,
	}, Runtime{
		ConfigPath: writeConfig(t, `
cron: "0 9 * * 1-5"
command: [run]
attempts: 2
deadLetter:
  subject: schedule.failed
  attempts: 2
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: files,
		JetStream:  jetstream,
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Publisher:  publisher,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a command failure")
	}
	if InputExitCode(err) {
		t.Error("schedule failure was reported as an input failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if jetstream.getStream != "" || jetstream.getSequence != 0 {
		t.Errorf("fetched %q/%d, want no source message", jetstream.getStream, jetstream.getSequence)
	}
	if files.writes != 0 {
		t.Errorf("wrote %d files, want no inputs", files.writes)
	}
	if runner.calls != 1 {
		t.Errorf("runner calls = %d, want one command", runner.calls)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(publisher.messages))
	}
	if got := publisher.messages[0].Header.Get(deadLetterHeaderPrefix + "Run"); got != "weekday-report-4k2p9" {
		t.Errorf("Octoba-Run = %q, want the run name", got)
	}
}

func TestRunExecutesResolvedCommand(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	runner := &fakeRunner{run: func(_ context.Context, command Command) error {
		_, _ = command.Stdout.Write([]byte("command output\n"))
		_, _ = command.Stderr.Write([]byte("command error\n"))
		return nil
	}}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	publisher := &fakePublisher{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [run, "{{body.order}}"]
args: ["{{header.tenant}}"]
out:
  - subject: review.created
    default: "{{body.order}}"
attempts: 1
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{
				Subject: "orders.created",
				Data:    []byte(`{"order":123}`),
				Header:  nats.Header{"Tenant": {"acme"}},
			},
			info: &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Publisher:  publisher,
		Executable: "/usr/local/bin/octoba",
		Stdout:     stdout,
		Stderr:     stderr,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if len(runner.commands) != 1 {
		t.Fatalf("runner commands = %d, want 1", len(runner.commands))
	}
	command := runner.commands[0]
	if command.Name != "run" {
		t.Errorf("command name = %q, want run", command.Name)
	}
	if got := strings.Join(command.Args, " "); got != "123 acme" {
		t.Errorf("command args = %q, want %q", got, "123 acme")
	}
	if got := environmentValue(command.Env, "OUTPUT_REVIEW_CREATED"); got != "/outputs/review-created.json" {
		t.Errorf("OUTPUT_REVIEW_CREATED = %q, want %q", got, "/outputs/review-created.json")
	}
	path := environmentValue(command.Env, "PATH")
	if !strings.Contains(string(os.PathListSeparator)+path+string(os.PathListSeparator), string(os.PathListSeparator)+"/usr/local/bin"+string(os.PathListSeparator)) {
		t.Errorf("PATH = %q, want the Octoba binary directory", path)
	}
	if stdout.String() != "command output\n" {
		t.Errorf("stdout = %q, want the command output", stdout.String())
	}
	if stderr.String() != "command error\n" {
		t.Errorf("stderr = %q, want the command error", stderr.String())
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d outputs, want one", len(publisher.messages))
	}
	if publisher.messages[0].Subject != "review.created" {
		t.Errorf("output subject = %q, want review.created", publisher.messages[0].Subject)
	}
	if string(publisher.messages[0].Data) != "123" {
		t.Errorf("output data = %q, want the resolved default", publisher.messages[0].Data)
	}
}

func TestRunCommandFailureExitsOne(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	runner := &fakeRunner{err: &CommandFailure{Code: 7}}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Executable: "/usr/local/bin/octoba",
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a command failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "7") {
		t.Errorf("error = %q, want the child exit code", err)
	}
	if runner.calls != 1 {
		t.Errorf("runner calls = %d, want 1", runner.calls)
	}
}

func TestRunCommandAuthentication(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		repos    string
		token    string
		wantEnv  map[string]string
		wantMint bool
	}{
		{
			name:  "github.com token",
			repos: "  - uri: https://github.com/zon/octoba\n    githubInstallationId: \"1\"\n",
			token: "command-installation-token",
			wantEnv: map[string]string{
				"GH_TOKEN":            "command-installation-token",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
			},
			wantMint: true,
		},
		{
			name:  "enterprise host",
			repos: "  - uri: https://github.example.com/zon/octoba\n    githubInstallationId: \"1\"\n",
			token: "enterprise-installation-token",
			wantEnv: map[string]string{
				"GH_TOKEN":            "",
				"GH_HOST":             "github.example.com",
				"GH_ENTERPRISE_TOKEN": "enterprise-installation-token",
			},
			wantMint: true,
		},
		{
			name:  "ssh only",
			repos: "  - uri: github.com/zon/octoba\n",
			token: "unused-token",
			wantEnv: map[string]string{
				"GH_TOKEN":            "",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := &fakeTokenSource{token: tt.token}
			runner := &fakeRunner{}
			files := newFakeFilesystem()
			gitDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(gitDir, GitPrivateKeyFile), []byte("key"), 0o600); err != nil {
				t.Fatalf("write private key: %v", err)
			}

			err := Run(context.Background(), Args{
				Stream:   "octoba",
				Epoch:    created.Format(time.RFC3339),
				Sequence: 42,
				Subject:  "orders.created",
			}, Runtime{
				ConfigPath:   writeConfig(t, "command: [gh, repo, view]\nrepos:\n"+tt.repos+"attempts: 1\n"),
				InputDir:     "/inputs",
				WorkspaceDir: t.TempDir(),
				GitDir:       gitDir,
				Getenv:       workEnvironment(),
				Environ: func() []string {
					return []string{
						"GH_TOKEN=stale",
						"GH_HOST=stale",
						"GH_ENTERPRISE_TOKEN=stale",
						"KEEP=value",
					}
				},
				Filesystem: files,
				JetStream: &fakeJetStream{
					message: &nats.RawStreamMsg{Data: []byte(`{}`)},
					info:    &nats.StreamInfo{Created: created},
				},
				Clock:      fakeClock{now: created},
				Cloner:     &fakeCloner{},
				Tokens:     tokens,
				Runner:     runner,
				Executable: "/usr/local/bin/octoba",
				Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if len(runner.commands) != 1 {
				t.Fatalf("commands = %d, want one", len(runner.commands))
			}
			command := runner.commands[0]
			for name, want := range tt.wantEnv {
				if got := environmentValue(command.Env, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if got := environmentValue(command.Env, "KEEP"); got != "value" {
				t.Errorf("KEEP = %q, want value", got)
			}

			if tt.wantMint {
				if len(tokens.repos) != 2 {
					t.Errorf("token repos = %+v, want the clone and command to share one token source", tokens.repos)
				}
			} else if len(tokens.repos) != 0 {
				t.Errorf("token repos = %+v, want none for SSH only", tokens.repos)
			}

			if strings.Contains(strings.Join(command.Args, " "), tt.token) {
				t.Errorf("command args = %v, want no token", command.Args)
			}
			for path, data := range files.files {
				if strings.Contains(string(data), tt.token) {
					t.Errorf("file %q holds the installation token", path)
				}
			}
		})
	}
}

func TestRunCommandTokenFailureExitsOneWithoutCommandOrOutput(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tokens := &failingCommandTokenSource{
		token: "clone-installation-token",
		err:   errors.New("token exchange failed"),
	}
	runner := &fakeRunner{}
	publisher := &fakePublisher{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [gh, repo, view]
repos:
  - uri: https://github.com/zon/octoba
    githubInstallationId: "1"
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: t.TempDir(),
		GitDir:       t.TempDir(),
		Getenv:       workEnvironment(),
		Filesystem:   newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Cloner:     &fakeCloner{},
		Tokens:     tokens,
		Runner:     runner,
		Publisher:  publisher,
		Executable: "/usr/local/bin/octoba",
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a command token failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "token exchange failed") {
		t.Errorf("error = %q, want the token failure", err)
	}
	if tokens.calls != 2 {
		t.Errorf("token calls = %d, want the clone and command mint", tokens.calls)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want no output", publisher.publishes)
	}
}

func TestRunForwardsSignalsToCommand(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	signals := make(chan os.Signal, 1)
	received := make(chan os.Signal, 1)
	runner := &fakeRunner{run: func(ctx context.Context, command Command) error {
		select {
		case signal := <-command.Signals:
			received <- signal
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	signals <- os.Interrupt

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := Run(ctx, Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Executable: "/usr/local/bin/octoba",
		Signals:    signals,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	select {
	case signal := <-received:
		if signal != os.Interrupt {
			t.Errorf("signal = %v, want %v", signal, os.Interrupt)
		}
	case <-time.After(time.Second):
		t.Fatal("command did not receive the signal")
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
			name:   "fetch rejected",
			getErr: errors.New("message fetch rejected"),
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
	calls    int
	commands []Command
	err      error
	run      func(context.Context, Command) error
}

func (f *fakeRunner) Run(ctx context.Context, command Command) error {
	f.calls++
	f.commands = append(f.commands, command)
	if f.run != nil {
		return f.run(ctx, command)
	}
	return f.err
}

type failingCommandTokenSource struct {
	token string
	err   error
	calls int
}

func (f *failingCommandTokenSource) Token(_ context.Context, _ config.Repo) (string, error) {
	f.calls++
	if f.calls > 1 {
		return "", f.err
	}
	return f.token, nil
}

func TestRunCommandUsesGitIdentityForCommitsAndTags(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	workspace := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = image\n\temail = image@example.com\n"), 0o644); err != nil {
		t.Fatalf("write image git config: %v", err)
	}
	script := filepath.Join(t.TempDir(), "commit.sh")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
set -e
git init -q .
git config user.name image-local
git config user.email image-local@example.com
echo hello > file.txt
git add file.txt
git commit -q -m initial
git tag -a v1 -m release
`), 0o755); err != nil {
		t.Fatalf("write command script: %v", err)
	}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [sh, `+script+`]
git:
  user:
    name: octocat
    email: octocat@example.com
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: workspace,
		Getenv:       workEnvironment(),
		Environ: func() []string {
			return []string{
				"HOME=" + home,
				"PATH=" + os.Getenv("PATH"),
				"GIT_AUTHOR_NAME=image",
				"GIT_AUTHOR_EMAIL=image@example.com",
				"GIT_COMMITTER_NAME=image",
				"GIT_COMMITTER_EMAIL=image@example.com",
			}
		},
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:  fakeClock{now: created},
		Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	commit := gitOutput(t, workspace, "log", "-1", "--format=%an <%ae> / %cn <%ce>")
	if commit != "octocat <octocat@example.com> / octocat <octocat@example.com>" {
		t.Errorf("commit identity = %q, want the configured identity", commit)
	}
	tagger := gitOutput(t, workspace, "for-each-ref", "refs/tags/v1", "--format=%(taggername) %(taggeremail)")
	if tagger != "octocat <octocat@example.com>" {
		t.Errorf("tagger identity = %q, want the configured identity", tagger)
	}
}

func TestRunCommandUsesDefaultGitIdentity(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, "command: [run]\nattempts: 1\n"),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Environ: func() []string {
			return []string{
				"GIT_AUTHOR_NAME=image",
				"GIT_AUTHOR_EMAIL=image@example.com",
				"GIT_COMMITTER_NAME=image",
				"GIT_COMMITTER_EMAIL=image@example.com",
				"KEEP=value",
			}
		},
		Filesystem: newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:  fakeClock{now: created},
		Runner: runner,
		Secret: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(runner.commands) != 1 {
		t.Fatalf("commands = %d, want one", len(runner.commands))
	}
	command := runner.commands[0]
	for name, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "ralph-zon[bot]",
		"GIT_COMMITTER_NAME":  "ralph-zon[bot]",
		"GIT_AUTHOR_EMAIL":    "ralph-zon[bot]@users.noreply.github.com",
		"GIT_COMMITTER_EMAIL": "ralph-zon[bot]@users.noreply.github.com",
		"KEEP":                "value",
	} {
		if got := environmentValue(command.Env, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestRunScheduleCommandUsesGitIdentity(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     1,
	}, Runtime{
		ConfigPath: writeConfig(t, `
cron: "0 9 * * 1-5"
command: [run]
git:
  user:
    name: octocat
    email: octocat@example.com
attempts: 1
`),
		InputDir:   "/inputs",
		Getenv:     workEnvironment(),
		Filesystem: newFakeFilesystem(),
		JetStream:  &fakeJetStream{},
		Clock:      fakeClock{now: created},
		Runner:     runner,
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(runner.commands) != 1 {
		t.Fatalf("commands = %d, want one", len(runner.commands))
	}
	command := runner.commands[0]
	for name, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "octocat",
		"GIT_COMMITTER_NAME":  "octocat",
		"GIT_AUTHOR_EMAIL":    "octocat@example.com",
		"GIT_COMMITTER_EMAIL": "octocat@example.com",
	} {
		if got := environmentValue(command.Env, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}
