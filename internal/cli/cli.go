package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/alecthomas/kong"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/version"
)

// App is the root of the octoba command tree.
type App struct {
	Version    kong.VersionFlag  `name:"version" help:"Print version information and quit."`
	Context    string            `help:"Target this Kubernetes context."`
	Apply      ApplyCmd          `cmd:"" help:"Create or update a repository's resources."`
	Delete     DeleteCmd         `cmd:"" help:"Remove a repository's resources."`
	Bootstrap  BootstrapCmd      `cmd:"" help:"Create the cluster-wide Octoba resources."`
	Validate   ValidateCmd       `cmd:"" help:"Validate an output before publishing it."`
	Output     OutputCmd         `cmd:"" help:"Validate an output and write its file before publishing it."`
	Input      InputCmd          `cmd:"" help:"Print the workflow input to standard output."`
	Publish    PublishCmd        `cmd:"" help:"Post a Workflow that publishes a message to a trigger subject."`
	Message    PublishMessageCmd `cmd:"" name:"publish-message" hidden:"" help:"Publish a message inside a publish Workflow."`
	Controller ControllerCmd     `cmd:"" help:"Run the cluster-wide controller."`
	Work       WorkCmd           `cmd:"" help:"Run one workflow step."`
	Gateway    GatewayCmd        `cmd:"" help:"Run the webhook gateway."`
}

func resolveContext(flagContext string, set *config.Set) string {
	if flagContext != "" {
		return flagContext
	}
	if set == nil {
		return ""
	}
	return set.Context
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
		kong.Vars{"version": version.Get()},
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
		return 1
	}
	if err := ctx.Run(&app); err != nil {
		fmt.Fprintf(stderr, "octoba: %v\n", err)
		var exitCoder interface{ ExitCode() int }
		if errors.As(err, &exitCoder) {
			return exitCoder.ExitCode()
		}
		return 1
	}
	return 0
}
