package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// CommandFailure reports a child process that exited with a non-zero status.
type CommandFailure struct {
	Code int
	Err  error
}

// Error returns the command failure text with the child exit code.
func (e *CommandFailure) Error() string {
	if e == nil {
		return "command failed"
	}
	return fmt.Sprintf("command exited with code %d", e.Code)
}

// Unwrap returns the child wait error.
func (e *CommandFailure) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// OSRunner runs a command as a child process.
type OSRunner struct{}

// Run starts the command, forwards signals, and waits for it to exit.
func (OSRunner) Run(ctx context.Context, command Command) error {
	if command.Name == "" {
		return fmt.Errorf("run command: name is empty")
	}

	child := exec.CommandContext(ctx, command.Name, command.Args...)
	child.WaitDelay = 5 * time.Second
	child.Env = command.Env
	child.Dir = command.Dir
	child.Stdin = command.Stdin
	child.Stdout = command.Stdout
	child.Stderr = command.Stderr
	if err := child.Start(); err != nil {
		return fmt.Errorf("start command %q: %w", command.Name, err)
	}

	signals, stop := commandSignals(command.Signals)
	defer stop()

	done := make(chan error, 1)
	go func() {
		done <- child.Wait()
	}()

	for {
		select {
		case received, ok := <-signals:
			if !ok {
				signals = nil
				continue
			}
			if received != nil {
				_ = child.Process.Signal(received)
			}
		case err := <-done:
			return commandExitFailure(err)
		case <-ctx.Done():
			err := <-done
			if err == nil {
				return ctx.Err()
			}
			return commandExitFailure(err)
		}
	}
}

func commandSignals(signals <-chan os.Signal) (<-chan os.Signal, func()) {
	if signals != nil {
		return signals, func() {}
	}

	notified := make(chan os.Signal, 1)
	signal.Notify(notified, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	return notified, func() {
		signal.Stop(notified)
	}
}

func commandExitFailure(err error) error {
	if err == nil {
		return nil
	}

	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}

	code := exit.ExitCode()
	if code < 0 {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			code = 128 + int(status.Signal())
		}
	}
	return &CommandFailure{Code: code, Err: err}
}
