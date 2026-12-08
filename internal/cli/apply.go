package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// ApplyCmd creates or updates a repository's resources.
type ApplyCmd struct {
	Repo                string            `help:"Repository host and path. Defaults to the Git origin."`
	GitPrivateKey       string            `help:"Path to the SSH private key for a missing octoba-git Secret."`
	GitKnownHosts       string            `help:"Path to the known hosts file for a missing octoba-git Secret."`
	GitHubAppID         string            `name:"github-app-id" help:"GitHub App ID for a missing octoba-git Secret."`
	GitHubAppPrivateKey string            `name:"github-app-private-key" help:"Path to the GitHub App private key for a missing octoba-git Secret."`
	ModelAPIKey         map[string]string `name:"model-api-key" help:"API key file for an OpenCode provider as <provider>=<path>. May be repeated."`
	NATSURL             string            `name:"nats-url" help:"NATS URL for this command's connection. Defaults to the cluster config."`
}

func (c *ApplyCmd) Run(app *App) error {
	options := c.options(app.Context)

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
	Context             string
	Repo                string
	GitPrivateKey       string
	GitKnownHosts       string
	GitHubAppID         string
	GitHubAppPrivateKey string
	ModelAPIKeys        map[string]string
	NATSURL             string
}

func (c *ApplyCmd) options(contextName string) applyOptions {
	return applyOptions{
		Context:             contextName,
		Repo:                c.Repo,
		GitPrivateKey:       c.GitPrivateKey,
		GitKnownHosts:       c.GitKnownHosts,
		GitHubAppID:         c.GitHubAppID,
		GitHubAppPrivateKey: c.GitHubAppPrivateKey,
		ModelAPIKeys:        c.ModelAPIKey,
		NATSURL:             c.NATSURL,
	}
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

	gitCredentials, err := readGitCredentials(options)
	if err != nil {
		return err
	}
	modelAPIKeys, err := readModelAPIKeys(options)
	if err != nil {
		return err
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		client.CoreV1().Secrets(set.OctobaNamespace),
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

	return apply.ApplyConfigSet(
		ctx,
		apply.ApplyInputs{
			Set:                 set,
			Identity:            identity,
			Cluster:             cluster,
			Secret:              secret,
			GitPrivateKey:       gitCredentials.PrivateKey,
			GitKnownHosts:       gitCredentials.KnownHosts,
			GitHubAppID:         gitCredentials.GitHubAppID,
			GitHubAppPrivateKey: gitCredentials.GitHubAppPrivateKey,
			ModelAPIKeys:        modelAPIKeys,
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

func readGitCredentials(options applyOptions) (apply.GitCredentials, error) {
	credentials := apply.GitCredentials{}
	if options.GitPrivateKey != "" {
		data, err := os.ReadFile(options.GitPrivateKey)
		if err != nil {
			return apply.GitCredentials{}, fmt.Errorf("read --git-private-key %q: %w", options.GitPrivateKey, err)
		}
		credentials.PrivateKey = data
	}
	if options.GitKnownHosts != "" {
		data, err := os.ReadFile(options.GitKnownHosts)
		if err != nil {
			return apply.GitCredentials{}, fmt.Errorf("read --git-known-hosts %q: %w", options.GitKnownHosts, err)
		}
		credentials.KnownHosts = data
	}
	if options.GitHubAppID != "" {
		credentials.GitHubAppID = []byte(options.GitHubAppID)
	}
	if options.GitHubAppPrivateKey != "" {
		data, err := os.ReadFile(options.GitHubAppPrivateKey)
		if err != nil {
			return apply.GitCredentials{}, fmt.Errorf("read --github-app-private-key %q: %w", options.GitHubAppPrivateKey, err)
		}
		credentials.GitHubAppPrivateKey = data
	}
	return credentials, nil
}

func readModelAPIKeys(options applyOptions) (map[string][]byte, error) {
	if len(options.ModelAPIKeys) == 0 {
		return nil, nil
	}

	keys := make(map[string][]byte, len(options.ModelAPIKeys))
	for provider, path := range options.ModelAPIKeys {
		if provider == "" {
			return nil, fmt.Errorf("--model-api-key: provider is empty")
		}
		if path == "" {
			return nil, fmt.Errorf("--model-api-key %s: path is empty", provider)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read --model-api-key %s=%q: %w", provider, path, err)
		}
		keys[provider] = data
	}
	return keys, nil
}

func applyLeaseHolder() string {
	return fmt.Sprintf("octoba-apply-%d", os.Getpid())
}
