package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"k8s.io/client-go/dynamic"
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
	dynamicClient, err := kubernetesDynamicClient(options.Context)
	if err != nil {
		return err
	}
	return applyConfigSetWith(context.Background(), client, dynamicClient, bootstrap.Connect, root, set, options)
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
	return applyRepositoryAtWith(ctx, client, nil, bootstrap.Connect, root, options)
}

func applyRepositoryAtWith(
	ctx context.Context,
	client kubernetes.Interface,
	dynamicClient dynamic.Interface,
	connect natsConnector,
	root string,
	options applyOptions,
) error {
	if err := options.validate(); err != nil {
		return err
	}
	set, err := config.Load(root)
	if err != nil {
		return err
	}
	return applyConfigSetWith(ctx, client, dynamicClient, connect, root, set, options)
}

func applyConfigSet(ctx context.Context, client kubernetes.Interface, root string, set *config.Set, options applyOptions) error {
	return applyConfigSetWith(ctx, client, nil, bootstrap.Connect, root, set, options)
}

func applyConfigSetWith(
	ctx context.Context,
	client kubernetes.Interface,
	dynamicClient dynamic.Interface,
	connect natsConnector,
	root string,
	set *config.Set,
	options applyOptions,
) error {
	if err := options.validate(); err != nil {
		return err
	}

	cluster, err := apply.LoadClusterConfig(ctx, client.CoreV1().ConfigMaps(set.OctobaNamespace), set.OctobaNamespace)
	if err != nil {
		return err
	}

	ttl, err := cluster.WorkflowTTL()
	if err != nil {
		return fmt.Errorf("cluster config in namespace %q: %w", set.OctobaNamespace, err)
	}
	set, err = config.Load(root, config.WithWorkflowTTL(ttl))
	if err != nil {
		return err
	}

	identity, err := repository.Resolve(root, options.Repo)
	if err != nil {
		return err
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		client.CoreV1().Secrets(set.OctobaNamespace),
		cluster.NATS.URL,
		cluster.NATS.Secret,
	)
	if err != nil {
		return err
	}

	stream, err := connect(connection, secret)
	if err != nil {
		return err
	}
	defer stream.Close()

	return apply.ApplyConfigSet(
		ctx,
		apply.ApplyInputs{
			Set:             set,
			Identity:        identity,
			Cluster:         cluster,
			Secret:          secret,
			ImageRepository: options.ImageRepository,
			ImageTag:        options.ImageTag,
		},
		apply.ApplyRuntime{
			Resources:    apply.NewKubernetesResourceStore(client, dynamicClient),
			Stream:       stream,
			Leases:       client.CoordinationV1().Leases(set.OctobaNamespace),
			LeaseOptions: apply.StreamLeaseOptions{Holder: applyLeaseHolder()},
		},
	)
}

func kubernetesDynamicClient(contextName string) (dynamic.Interface, error) {
	config, err := kubernetesConfig(contextName)
	if err != nil {
		return nil, err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create dynamic Kubernetes client: %w", err)
	}
	return client, nil
}

func applyLeaseHolder() string {
	return fmt.Sprintf("octoba-apply-%d", os.Getpid())
}
