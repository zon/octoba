package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/publish"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// PublishCmd posts a Workflow that publishes a message to a trigger subject.
type PublishCmd struct {
	Subject   string `arg:"" help:"Literal NATS subject."`
	File      string `arg:"" optional:"" help:"Message file, or standard input when -. Defaults to an empty payload."`
	Namespace string `short:"n" help:"Namespace holding the OctobaConfig. Defaults to the local config namespace."`
}

func (c *PublishCmd) Run(app *App) error {
	namespace := c.Namespace
	contextName := app.Context
	var set *config.Set
	if namespace == "" || contextName == "" {
		if _, err := os.Stat(config.ConfigFile); err == nil {
			loaded, loadErr := config.Load(".")
			if loadErr != nil {
				return loadErr
			}
			set = loaded
		}
	}
	if namespace == "" {
		if set == nil || len(set.Configs) == 0 || set.Configs[0] == nil {
			return fmt.Errorf("publish: --namespace is required without %s", config.ConfigFile)
		}
		namespace = set.Configs[0].Namespace
	}
	contextName = resolveContext(contextName, set)

	client, dynamicClient, err := publishClients(contextName)
	if err != nil {
		return err
	}
	return runPublish(context.Background(), publish.Args{
		Namespace: namespace,
		Subject:   c.Subject,
		File:      c.File,
	}, publish.Runtime{Client: client, Dynamic: dynamicClient})
}

var runPublish = publish.RunContext

var publishClients = func(contextName string) (kubernetes.Interface, dynamic.Interface, error) {
	client, err := kubernetesClient(contextName)
	if err != nil {
		return nil, nil, err
	}
	dynamicClient, err := kubernetesDynamicClient(contextName)
	if err != nil {
		return nil, nil, err
	}
	return client, dynamicClient, nil
}
