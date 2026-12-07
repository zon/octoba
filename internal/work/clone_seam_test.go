//go:build seam

package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunClonesRepositoriesBeforeCommand(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	knownHosts := filepath.Join(gitDir, GitKnownHostsFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	if err := os.WriteFile(knownHosts, []byte("github.com ssh-ed25519 AAAA"), 0o600); err != nil {
		t.Fatalf("write known hosts: %v", err)
	}
	cloner := &fakeCloner{}
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
repos:
  - uri: github.com/zon/octoba
  - uri: gitlab.com/group/service.git
    dir: service
    workingDir: true
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: "/workspace",
		GitDir:       gitDir,
		Getenv:       workEnvironment(),
		Filesystem:   newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Cloner:     cloner,
		Runner:     runner,
		Executable: "/usr/local/bin/octoba",
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if len(cloner.clones) != 2 {
		t.Fatalf("clones = %+v, want two repositories", cloner.clones)
	}
	want := []Clone{
		{
			URL:        "git@github.com:zon/octoba",
			Directory:  "/workspace/octoba",
			PrivateKey: privateKey,
			KnownHosts: knownHosts,
		},
		{
			URL:        "git@gitlab.com:group/service.git",
			Directory:  "/workspace/service",
			PrivateKey: privateKey,
			KnownHosts: knownHosts,
		},
	}
	for index, expected := range want {
		if cloner.clones[index] != expected {
			t.Errorf("clone[%d] = %+v, want %+v", index, cloner.clones[index], expected)
		}
	}

	if len(runner.commands) != 1 {
		t.Fatalf("commands = %d, want one", len(runner.commands))
	}
	if got, want := runner.commands[0].Dir, "/workspace/service"; got != want {
		t.Errorf("command directory = %q, want %q", got, want)
	}
}

func TestRunClonesWithoutKnownHosts(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	gitDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gitDir, GitPrivateKeyFile), []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	cloner := &fakeCloner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
repos:
  - uri: github.com/zon/octoba
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: "/workspace",
		GitDir:       gitDir,
		Getenv:       workEnvironment(),
		Filesystem:   newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Cloner:     cloner,
		Runner:     &fakeRunner{},
		Executable: "/usr/local/bin/octoba",
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if len(cloner.clones) != 1 {
		t.Fatalf("clones = %+v, want one repository", cloner.clones)
	}
	if cloner.clones[0].KnownHosts != "" {
		t.Errorf("known hosts = %q, want the image default", cloner.clones[0].KnownHosts)
	}
}

func TestRunCloneFailureExitsOneWithoutCommandOrOutput(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	gitDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gitDir, GitPrivateKeyFile), []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	cloner := &fakeCloner{err: errors.New("host key verification failed")}
	runner := &fakeRunner{}
	publisher := &fakePublisher{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
repos:
  - uri: github.com/zon/octoba
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: "/workspace",
		GitDir:       gitDir,
		Getenv:       workEnvironment(),
		Filesystem:   newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Cloner:     cloner,
		Runner:     runner,
		Publisher:  publisher,
		Executable: "/usr/local/bin/octoba",
		Secret:     &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats"}},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a clone failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "git@github.com:zon/octoba") {
		t.Errorf("error = %q, want it to name the repository", err)
	}
	if runner.calls != 0 {
		t.Errorf("runner calls = %d, want no command", runner.calls)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want no output", publisher.publishes)
	}
}

func TestRunCommandWorkingDirectoryDefaultsToWorkspace(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	gitDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gitDir, GitPrivateKeyFile), []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	runner := &fakeRunner{}

	err := Run(context.Background(), Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  "orders.created",
	}, Runtime{
		ConfigPath: writeConfig(t, `
command: [run]
repos:
  - uri: github.com/zon/octoba
attempts: 1
`),
		InputDir:     "/inputs",
		WorkspaceDir: "/work",
		GitDir:       gitDir,
		Getenv:       workEnvironment(),
		Filesystem:   newFakeFilesystem(),
		JetStream: &fakeJetStream{
			message: &nats.RawStreamMsg{Data: []byte(`{}`)},
			info:    &nats.StreamInfo{Created: created},
		},
		Clock:      fakeClock{now: created},
		Cloner:     &fakeCloner{},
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
	if got := runner.commands[0].Dir; got != "/work" {
		t.Errorf("command directory = %q, want /work", got)
	}
}

type fakeCloner struct {
	clones []Clone
	err    error
}

func (f *fakeCloner) Clone(_ context.Context, clone Clone) error {
	f.clones = append(f.clones, clone)
	return f.err
}
