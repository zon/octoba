package work

import (
	"context"
	"errors"
	"io"
	"os"

	corev1 "k8s.io/api/core/v1"
)

// Connector opens a NATS client from the work settings and credentials.
type Connector func(Settings, *corev1.Secret) (*Client, error)

// Runtime holds the dependencies a work run loads or replaces.
type Runtime struct {
	ConfigPath    string
	CredentialDir string
	InputDir      string
	WorkspaceDir  string
	GitDir        string
	Getenv        func(string) string
	Environ       func() []string
	Executable    string
	Filesystem    Filesystem
	JetStream     JetStream
	Publisher     MessagePublisher
	Clock         Clock
	Runner        Runner
	Cloner        Cloner
	Tokens        TokenSource
	Stdin         io.Reader
	Stdout        io.Writer
	Stderr        io.Writer
	Signals       <-chan os.Signal
	Secret        *corev1.Secret
	Connect       Connector
}

func (r Runtime) withDefaults() Runtime {
	if r.ConfigPath == "" {
		r.ConfigPath = ConfigPath
	}
	if r.CredentialDir == "" {
		r.CredentialDir = CredentialDir
	}
	if r.InputDir == "" {
		r.InputDir = InputDir
	}
	if r.WorkspaceDir == "" {
		r.WorkspaceDir = WorkspaceDir
	}
	if r.GitDir == "" {
		r.GitDir = GitDir
	}
	if r.Getenv == nil {
		r.Getenv = os.Getenv
	}
	if r.Filesystem == nil {
		r.Filesystem = OSFilesystem{}
	}
	if r.Clock == nil {
		r.Clock = SystemClock{}
	}
	return r
}

// Run loads the work step, fetches its source message, writes its inputs, and
// publishes its outputs.
func Run(ctx context.Context, args Args, runtime Runtime) error {
	runtime = runtime.withDefaults()

	work, err := LoadConfig(runtime.ConfigPath)
	if err != nil {
		return err
	}
	settings, err := LoadSettings(runtime.Getenv)
	if err != nil {
		return err
	}

	secret := runtime.Secret
	if secret == nil {
		secret, err = LoadCredentials(runtime.CredentialDir, settings.Auth, settings.TLS)
		if err != nil {
			return err
		}
	}

	jetstream := runtime.JetStream
	publisher := runtime.Publisher
	var client *Client
	if jetstream == nil {
		connect := runtime.Connect
		if connect == nil {
			connect = Connect
		}
		client, err = connect(settings, secret)
		if err != nil {
			return err
		}
		defer client.Close()
		jetstream = client.JetStream
		if publisher == nil {
			publisher = client.Publisher
		}
	}

	var plan *Plan
	if work.Cron == "" {
		source, fetchErr := FetchSource(ctx, jetstream, args)
		if fetchErr != nil {
			return finishInputFailure(ctx, publisher, runtime.Clock, work, args, source, fetchErr)
		}
		built, buildErr := BuildPlan(args, work, settings, source, runtime.InputDir)
		if buildErr != nil {
			return finishInputFailure(ctx, publisher, runtime.Clock, work, args, source, buildErr)
		}
		plan = built
	} else {
		plan = BuildSchedulePlan(args, work, settings)
	}

	executor := &Executor{
		Filesystem:   runtime.Filesystem,
		Clock:        runtime.Clock,
		Runner:       runtime.Runner,
		Cloner:       runtime.Cloner,
		Tokens:       runtime.Tokens,
		Publisher:    publisher,
		Environ:      runtime.Environ,
		Executable:   runtime.Executable,
		WorkspaceDir: runtime.WorkspaceDir,
		GitDir:       runtime.GitDir,
		Stdin:        runtime.Stdin,
		Stdout:       runtime.Stdout,
		Stderr:       runtime.Stderr,
		Signals:      runtime.Signals,
	}
	return executor.Execute(ctx, plan)
}

func finishInputFailure(ctx context.Context, publisher MessagePublisher, clock Clock, work Config, args Args, source Source, failure error) error {
	if err := publishInputDeadLetter(ctx, publisher, clock, work, args, source, failure); err != nil {
		return errors.Join(failure, err)
	}
	return failure
}

// ExitCode returns the process exit code for a work error.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var failure *InputFailure
	if errors.As(err, &failure) {
		return failure.ExitCode()
	}
	return 1
}
