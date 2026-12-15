package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// DeleteCmd deletes a repository's OctobaConfig.
type DeleteCmd struct {
	Repo    string        `help:"Repository host and path. Defaults to the Git origin."`
	Config  string        `help:"Delete only this config file. Defaults to every config file."`
	Timeout time.Duration `help:"How long to wait for the OctobaConfig finalizer." default:"2m"`
}

func (c *DeleteCmd) Run(app *App) error {
	root := "."
	set, err := config.Load(root)
	if err != nil {
		return err
	}
	options := c.options(resolveContext(app.Context, set))

	client, err := kubernetesClient(options.Context)
	if err != nil {
		return err
	}
	dynamicClient, err := kubernetesDynamicClient(options.Context)
	if err != nil {
		return err
	}
	return deleteConfigSetWith(context.Background(), client, dynamicClient, root, set, options)
}

type deleteOptions struct {
	Context string
	Repo    string
	Config  string
	Timeout time.Duration
}

func (c *DeleteCmd) options(contextName string) deleteOptions {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = apply.DefaultDeleteTimeout
	}
	return deleteOptions{
		Context: contextName,
		Repo:    c.Repo,
		Config:  c.Config,
		Timeout: timeout,
	}
}

func deleteRepositoryAt(ctx context.Context, client kubernetes.Interface, args ...any) error {
	return deleteRepositoryAtWith(ctx, client, args...)
}

func deleteRepositoryAtWith(ctx context.Context, client kubernetes.Interface, args ...any) error {
	parsed := parseDeleteArgs(args)
	set, err := config.Load(parsed.root)
	if err != nil {
		return err
	}
	return runDelete(ctx, client, parsed.dynamic, parsed.root, set, parsed.options)
}

func deleteConfigSet(ctx context.Context, client kubernetes.Interface, args ...any) error {
	return deleteConfigSetWith(ctx, client, args...)
}

func deleteConfigSetWith(ctx context.Context, client kubernetes.Interface, args ...any) error {
	parsed := parseDeleteArgs(args)
	set := parsed.set
	if set == nil {
		var err error
		set, err = config.Load(parsed.root)
		if err != nil {
			return err
		}
	}
	return runDelete(ctx, client, parsed.dynamic, parsed.root, set, parsed.options)
}

func runDelete(
	ctx context.Context,
	client kubernetes.Interface,
	dynamicClient dynamic.Interface,
	root string,
	set *config.Set,
	options deleteOptions,
) error {
	identity, err := repository.Resolve(root, options.Repo)
	if err != nil {
		return err
	}
	if options.Config != "" {
		found := false
		for _, cfg := range set.Configs {
			if cfg != nil && cfg.Name == options.Config {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("delete: config %q not found", options.Config)
		}
	}

	return apply.DeleteOctobaConfig(
		ctx,
		apply.DeleteInputs{
			Set:      set,
			Identity: identity,
			Config:   options.Config,
		},
		apply.DeleteRuntime{
			Client:  client,
			Configs: apply.NewOctobaConfigStore(dynamicClient),
			Timeout: options.Timeout,
		},
	)
}

type parsedDeleteArgs struct {
	dynamic dynamic.Interface
	root    string
	set     *config.Set
	options deleteOptions
}

func parseDeleteArgs(args []any) parsedDeleteArgs {
	parsed := parsedDeleteArgs{root: "."}
	for _, arg := range args {
		switch value := arg.(type) {
		case dynamic.Interface:
			if value != nil {
				parsed.dynamic = value
			}
		case string:
			parsed.root = value
		case *config.Set:
			parsed.set = value
		case deleteOptions:
			parsed.options = value
		case *deleteOptions:
			parsed.options = *value
		}
	}
	if parsed.options.Timeout <= 0 {
		parsed.options.Timeout = apply.DefaultDeleteTimeout
	}
	return parsed
}
