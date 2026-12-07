package cli

import (
	"context"
	"fmt"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// DeleteCmd removes a repository's resources.
type DeleteCmd struct {
	Repo    string `help:"Repository host and path. Defaults to the Git origin."`
	Config  string `help:"Delete only this config file. Defaults to every config file."`
	NATSURL string `name:"nats-url" help:"NATS URL for this command's connection. Defaults to the cluster config."`
}

func (c *DeleteCmd) Run(app *App) error {
	options := deleteOptions{
		Context: app.Context,
		Repo:    c.Repo,
		Config:  c.Config,
		NATSURL: c.NATSURL,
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
	return deleteConfigSetWith(context.Background(), client, dynamicClient, bootstrap.Connect, root, set, options)
}

type deleteOptions struct {
	Context string
	Repo    string
	Config  string
	NATSURL string
}

func deleteRepositoryAt(ctx context.Context, client kubernetes.Interface, root string, options deleteOptions) error {
	return deleteRepositoryAtWith(ctx, client, nil, bootstrap.Connect, root, options)
}

func deleteRepositoryAtWith(
	ctx context.Context,
	client kubernetes.Interface,
	dynamicClient dynamic.Interface,
	connect natsConnector,
	root string,
	options deleteOptions,
) error {
	set, err := config.Load(root)
	if err != nil {
		return err
	}
	return deleteConfigSetWith(ctx, client, dynamicClient, connect, root, set, options)
}

func deleteConfigSetWith(
	ctx context.Context,
	client kubernetes.Interface,
	dynamicClient dynamic.Interface,
	connect natsConnector,
	root string,
	set *config.Set,
	options deleteOptions,
) error {
	namespace := deleteConfigNamespace(set)
	cluster, err := apply.LoadClusterConfig(ctx, client.CoreV1().ConfigMaps(namespace), namespace)
	if err != nil {
		return err
	}

	identity, err := repository.Resolve(root, options.Repo)
	if err != nil {
		return err
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		client.CoreV1().Secrets(namespace),
		connectionURL(cluster.NATS.URL, options.NATSURL),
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

	consumers, ok := stream.(apply.ConsumerClient)
	if !ok {
		return fmt.Errorf("NATS client cannot delete consumers")
	}

	return apply.DeleteConfigSet(
		ctx,
		apply.DeleteInputs{
			Set:      set,
			Identity: identity,
			Config:   options.Config,
		},
		apply.DeleteRuntime{
			Resources: apply.NewKubernetesResourceStore(client, dynamicClient),
			Consumers: consumers,
			Stream:    cluster.NATS.Stream,
		},
	)
}

func deleteConfigNamespace(set *config.Set) string {
	if set != nil && set.OctobaNamespace != "" {
		return set.OctobaNamespace
	}
	return config.DefaultOctobaNamespace
}
