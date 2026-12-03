package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	"k8s.io/client-go/kubernetes"
)

// ApplyCmd creates or updates a repository's resources.
type ApplyCmd struct {
	Context         string `help:"Target this Kubernetes context."`
	Repo            string `help:"Repository host and path. Defaults to the Git origin."`
	ImageRepository string `name:"image-repository" required:"" help:"Octoba image repository for the work step init container."`
	ImageTag        string `name:"image-tag" required:"" help:"Octoba image tag for the work step init container."`
}

func (c *ApplyCmd) Run() error {
	options, err := c.options()
	if err != nil {
		return err
	}

	root := "."
	set, err := config.Load(root)
	if err != nil {
		return err
	}

	client, err := kubernetesClient(options.Context)
	if err != nil {
		return err
	}
	return applyConfigSet(context.Background(), client, root, set, options)
}

type applyOptions struct {
	Context         string
	Repo            string
	ImageRepository string
	ImageTag        string
}

func (c *ApplyCmd) options() (applyOptions, error) {
	options := applyOptions{
		Context:         c.Context,
		Repo:            c.Repo,
		ImageRepository: c.ImageRepository,
		ImageTag:        c.ImageTag,
	}
	if err := options.validate(); err != nil {
		return applyOptions{}, err
	}
	return options, nil
}

func (o applyOptions) validate() error {
	for _, required := range []struct {
		flag  string
		value string
	}{
		{flag: "--image-repository", value: o.ImageRepository},
		{flag: "--image-tag", value: o.ImageTag},
	} {
		if strings.TrimSpace(required.value) == "" {
			return fmt.Errorf("%s: required", required.flag)
		}
	}
	return nil
}

func applyRepository(ctx context.Context, client kubernetes.Interface, options applyOptions) error {
	return applyRepositoryAt(ctx, client, ".", options)
}

func applyRepositoryAt(ctx context.Context, client kubernetes.Interface, root string, options applyOptions) error {
	if err := options.validate(); err != nil {
		return err
	}
	set, err := config.Load(root)
	if err != nil {
		return err
	}
	return applyConfigSet(ctx, client, root, set, options)
}

func applyConfigSet(ctx context.Context, client kubernetes.Interface, root string, set *config.Set, options applyOptions) error {
	cluster, err := apply.LoadClusterConfig(ctx, client.CoreV1().ConfigMaps(set.OctobaNamespace), set.OctobaNamespace)
	if err != nil {
		return err
	}

	ttl, err := cluster.WorkflowTTL()
	if err != nil {
		return fmt.Errorf("cluster config in namespace %q: %w", set.OctobaNamespace, err)
	}
	if _, err := config.Load(root, config.WithWorkflowTTL(ttl)); err != nil {
		return err
	}

	return notImplemented("apply")
}
