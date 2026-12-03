package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/alecthomas/kong"
)

// App is the root of the octoba command tree.
type App struct {
	Apply      ApplyCmd      `cmd:"" help:"Create or update a repository's resources."`
	Delete     DeleteCmd     `cmd:"" help:"Remove a repository's resources."`
	Bootstrap  BootstrapCmd  `cmd:"" help:"Create the cluster-wide Octoba resources."`
	Validate   ValidateCmd   `cmd:"" help:"Validate an output before publishing it."`
	Dispatcher DispatcherCmd `cmd:"" help:"Run the cluster-wide dispatcher."`
	Work       WorkCmd       `cmd:"" help:"Run one workflow step."`
	Webhooks   WebhooksCmd   `cmd:"" help:"Deploy the webhook gateway."`
}

type ApplyCmd struct{}

func (*ApplyCmd) Run() error { return notImplemented("apply") }

type DeleteCmd struct{}

func (*DeleteCmd) Run() error { return notImplemented("delete") }

type BootstrapCmd struct{}

func (*BootstrapCmd) Run() error { return notImplemented("bootstrap") }

type ValidateCmd struct{}

func (*ValidateCmd) Run() error { return notImplemented("validate") }

type DispatcherCmd struct{}

func (*DispatcherCmd) Run() error { return notImplemented("dispatcher") }

type WorkCmd struct{}

func (*WorkCmd) Run() error { return notImplemented("work") }

type WebhooksCmd struct{}

func (*WebhooksCmd) Run() error { return notImplemented("webhooks") }

func notImplemented(command string) error {
	return fmt.Errorf("%s is not implemented", command)
}

// Run executes the command line and returns its exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	var app App
	var exitCode int
	exited := false

	parser, err := kong.New(
		&app,
		kong.Name("octoba"),
		kong.Description("Create container event flows with Argo Workflows and NATS."),
		kong.Writers(stdout, stderr),
		kong.Exit(func(code int) {
			exited = true
			exitCode = code
		}),
	)
	if err != nil {
		fmt.Fprintf(stderr, "octoba: %v\n", err)
		return 1
	}

	ctx, err := parser.Parse(args)
	if exited {
		return exitCode
	}
	if err != nil {
		parser.Errorf("%s", err)
		var exitCoder interface{ ExitCode() int }
		if errors.As(err, &exitCoder) {
			return exitCoder.ExitCode()
		}
		return 1
	}
	if err := ctx.Run(); err != nil {
		fmt.Fprintf(stderr, "octoba: %v\n", err)
		return 1
	}
	return 0
}
