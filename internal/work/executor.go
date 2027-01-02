package work

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zon/octoba/internal/config"
)

// Executor performs the side effects for a work plan.
type Executor struct {
	Filesystem         Filesystem
	Clock              Clock
	Runner             Runner
	Cloner             Cloner
	Tokens             TokenSource
	Publisher          MessagePublisher
	Environ            func() []string
	Executable         string
	WorkspaceDir       string
	GitDir             string
	OpenCodeConfigPath string
	OCRHome            string
	Getenv             func(string) string
	Stdin              io.Reader
	Stdout             io.Writer
	Stderr             io.Writer
	Signals            <-chan os.Signal
}

// Execute writes every input file and runs the work command.
func (e *Executor) Execute(ctx context.Context, plan *Plan) error {
	if plan == nil {
		return fmt.Errorf("execute work plan: plan is nil")
	}

	filesystem := e.Filesystem
	if filesystem == nil {
		filesystem = OSFilesystem{}
	}
	for _, input := range plan.Inputs {
		if err := filesystem.WriteFile(input.Path, input.Data, 0o644); err != nil {
			return e.fail(ctx, plan, fmt.Errorf("write input file %q: %w", input.Path, err))
		}
	}

	if err := setupOCRConfig(plan.Config, e.OpenCodeConfigPath, e.OCRHome, e.Getenv, filesystem); err != nil {
		return e.fail(ctx, plan, err)
	}

	tokens, err := e.tokenSource(plan.Config.Repos, e.gitDirectory())
	if err != nil {
		return e.fail(ctx, plan, err)
	}
	identity, err := resolveGitIdentity(plan.Config.Git)
	if err != nil {
		return e.fail(ctx, plan, err)
	}
	if err := e.clone(ctx, plan, tokens, identity); err != nil {
		return e.fail(ctx, plan, err)
	}
	auth, err := mintCommandAuth(ctx, tokens, plan.Config.Repos)
	if err != nil {
		return e.fail(ctx, plan, err)
	}

	command, err := e.command(plan, auth, identity)
	if err != nil {
		return e.fail(ctx, plan, err)
	}

	runner := e.Runner
	if runner == nil {
		runner = OSRunner{}
	}
	if err := runner.Run(ctx, command); err != nil {
		return e.fail(ctx, plan, fmt.Errorf("run command %q: %w", command.Name, err))
	}

	plan.Outputs = make([]Output, 0, len(plan.Config.Out))
	for _, configured := range plan.Config.Out {
		data, ok, err := readOutput(filesystem, configured)
		if err != nil {
			return e.fail(ctx, plan, err)
		}
		if !ok {
			continue
		}

		outputs, err := e.outputsFor(plan, configured, data)
		if err != nil {
			return e.fail(ctx, plan, err)
		}
		for index, output := range outputs {
			if err := e.publishOutput(ctx, plan, configured, output, index); err != nil {
				return e.fail(ctx, plan, err)
			}
			plan.Outputs = append(plan.Outputs, output)
		}
	}
	return nil
}

func (e *Executor) outputsFor(plan *Plan, configured config.Output, data []byte) ([]Output, error) {
	if !configured.Fanout {
		output := Output{Subject: configured.Subject, Data: data}
		if err := validateOutput(output, plan.Settings.PayloadLimit); err != nil {
			return nil, err
		}
		if err := validateOutputSchema(plan.Config, plan.Args, configured, data); err != nil {
			return nil, err
		}
		return []Output{output}, nil
	}

	body := Output{Subject: configured.Subject, Data: data}
	if err := validateOutputJSON(body); err != nil {
		return nil, err
	}
	items, err := SplitFanout(data)
	if err != nil {
		return nil, fmt.Errorf("validate output %q: %w", configured.Subject, err)
	}
	if err := validateOutputSchema(plan.Config, plan.Args, configured, data); err != nil {
		return nil, err
	}

	outputs := make([]Output, 0, len(items))
	for _, item := range items {
		output := Output{Subject: configured.Subject, Data: item}
		if err := validateOutput(output, plan.Settings.PayloadLimit); err != nil {
			return nil, err
		}
		outputs = append(outputs, output)
	}
	return outputs, nil
}

func (e *Executor) publishOutput(
	ctx context.Context,
	plan *Plan,
	configured config.Output,
	output Output,
	index int,
) error {
	if configured.Fanout {
		return publishFanoutOutput(ctx, e.Publisher, plan, output, index)
	}
	return publishOutput(ctx, e.Publisher, plan, output)
}

func (e *Executor) clone(ctx context.Context, plan *Plan, tokens TokenSource, identity config.GitUser) error {
	if len(plan.Config.Repos) == 0 {
		return nil
	}

	workspace := e.WorkspaceDir
	if workspace == "" {
		workspace = WorkspaceDir
	}
	gitDir := e.gitDirectory()
	clones, err := cloneSpecs(ctx, plan.Config.Repos, workspace, gitDir, tokens)
	if err != nil {
		return err
	}
	for index := range clones {
		clones[index].GitName = identity.Name
		clones[index].GitEmail = identity.Email
	}

	cloner := e.Cloner
	if cloner == nil {
		cloner = GitCloner{}
	}
	for _, clone := range clones {
		if err := cloner.Clone(ctx, clone); err != nil {
			return fmt.Errorf("clone repository %q: %w", clone.URL, err)
		}
	}
	return nil
}

func (e *Executor) gitDirectory() string {
	if e.GitDir == "" {
		return GitDir
	}
	return e.GitDir
}

func (e *Executor) tokenSource(repos []config.Repo, gitDir string) (TokenSource, error) {
	if e.Tokens != nil {
		return e.Tokens, nil
	}

	https := false
	for _, repo := range repos {
		_, transport, err := repo.CloneURL()
		if err == nil && transport == config.HTTPSTransport {
			https = true
			break
		}
	}
	if !https {
		return nil, nil
	}

	credentials, err := LoadGitHubAppCredentials(gitDir)
	if err != nil {
		return nil, err
	}
	return &GitHubApp{Credentials: credentials, Clock: e.Clock}, nil
}

func (e *Executor) fail(ctx context.Context, plan *Plan, failure error) error {
	if err := publishWorkDeadLetter(ctx, e.Publisher, plan, failure, e.now()); err != nil {
		return errors.Join(failure, err)
	}
	return failure
}

func (e *Executor) now() time.Time {
	if e.Clock == nil {
		return time.Now()
	}
	return e.Clock.Now()
}

func (e *Executor) command(plan *Plan, auth *commandAuth, identity config.GitUser) (Command, error) {
	if len(plan.Config.Command) == 0 || strings.TrimSpace(plan.Config.Command[0]) == "" {
		return Command{}, fmt.Errorf("run work command: command is empty")
	}

	environment := commandEnvironment(e.Environ, e.Executable, plan.Config.Out, auth)
	environment = applyGitIdentity(environment, identity.Name, identity.Email)

	return Command{
		Name:    plan.Config.Command[0],
		Args:    append(append([]string(nil), plan.Config.Command[1:]...), plan.Config.Args...),
		Env:     environment,
		Dir:     repositoryWorkingDirectory(e.WorkspaceDir, plan.Config.Repos),
		Stdin:   e.Stdin,
		Stdout:  writerOrStdout(e.Stdout),
		Stderr:  writerOrStderr(e.Stderr),
		Signals: e.Signals,
	}, nil
}

func commandEnvironment(environ func() []string, executable string, outputs []config.Output, auth *commandAuth) []string {
	if environ == nil {
		environ = os.Environ
	}
	environment := append([]string(nil), environ()...)

	for _, output := range outputs {
		name := output.EnvironmentName()
		if name == "" {
			continue
		}
		environment = setEnvironment(environment, name, output.FilePath())
	}
	environment = commandAuthEnvironment(environment, auth)

	if directory := executableDirectory(executable); directory != "" {
		path := prependPath(directory, environmentValue(environment, "PATH"))
		environment = setEnvironment(environment, "PATH", path)
	}
	return environment
}

func executableDirectory(executable string) string {
	if executable == "" {
		path, err := os.Executable()
		if err != nil {
			return ""
		}
		executable = path
	}
	return filepath.Dir(executable)
}

func setEnvironment(environment []string, name, value string) []string {
	prefix := name + "="
	for index, entry := range environment {
		if strings.HasPrefix(entry, prefix) {
			environment[index] = prefix + value
			return environment
		}
	}
	return append(environment, prefix+value)
}

func environmentValue(environment []string, name string) string {
	prefix := name + "="
	for _, entry := range environment {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

func prependPath(directory, path string) string {
	if directory == "" {
		return path
	}
	if path == "" {
		return directory
	}
	return directory + string(os.PathListSeparator) + path
}

func writerOrStdout(writer io.Writer) io.Writer {
	if writer == nil {
		return os.Stdout
	}
	return writer
}

func writerOrStderr(writer io.Writer) io.Writer {
	if writer == nil {
		return os.Stderr
	}
	return writer
}
