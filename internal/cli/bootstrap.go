package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// BootstrapCmd checks the cluster-wide Octoba settings.
type BootstrapCmd struct {
	Namespace       string `short:"n" default:"octoba" help:"Namespace holding the NATS Secret."`
	NATSURL         string `name:"nats-url" required:"" help:"NATS URL."`
	NATSSecret      string `name:"nats-secret" default:"nats" help:"Existing Secret holding NATS credentials and TLS files."`
	NATSStream      string `name:"nats-stream" default:"octoba" help:"Name of the JetStream stream carrying application messages."`
	DispatchTimeout string `name:"dispatch-timeout" default:"1h" help:"Terminal deadline for dispatch."`
}

func (c *BootstrapCmd) Run(app *App) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return c.run(ctx, app)
}

func (c *BootstrapCmd) run(ctx context.Context, app *App) error {
	options, err := c.options(app.Context)
	if err != nil {
		return err
	}

	client, err := kubernetesClient(options.Context)
	if err != nil {
		return err
	}
	return bootstrapCluster(ctx, client, options)
}

func bootstrapCluster(ctx context.Context, client kubernetes.Interface, options bootstrapOptions) error {
	return bootstrapClusterWith(ctx, client, bootstrap.Connect, options)
}

type natsConnector func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error)

func bootstrapClusterWith(ctx context.Context, client kubernetes.Interface, connect natsConnector, options bootstrapOptions) error {
	connection, secret, err := bootstrap.Load(ctx, client.CoreV1().Secrets(options.Namespace), options.NATSURL, options.NATSSecret)
	if err != nil {
		return err
	}

	natsClient, err := connect(connection, secret)
	if err != nil {
		return err
	}
	defer natsClient.Close()

	return bootstrap.ValidateNATS(natsClient, options.NATSStream, options.DispatchTimeout)
}

func kubernetesClient(contextName string) (kubernetes.Interface, error) {
	config, err := kubernetesConfig(contextName)
	if err != nil {
		return nil, err
	}

	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return client, nil
}

func kubernetesConfig(contextName string) (*rest.Config, error) {
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		overrides,
	).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load Kubernetes config: %w", err)
	}
	return config, nil
}

type bootstrapOptions struct {
	Context         string
	Namespace       string
	NATSURL         string
	NATSSecret      string
	NATSStream      string
	DispatchTimeout time.Duration
}

func (c *BootstrapCmd) options(contextName string) (bootstrapOptions, error) {
	options := bootstrapOptions{
		Context:    contextName,
		Namespace:  c.Namespace,
		NATSURL:    c.NATSURL,
		NATSSecret: c.NATSSecret,
		NATSStream: c.NATSStream,
	}

	for _, required := range []struct {
		flag  string
		value string
	}{
		{flag: "--namespace", value: options.Namespace},
		{flag: "--nats-url", value: options.NATSURL},
		{flag: "--nats-secret", value: options.NATSSecret},
		{flag: "--nats-stream", value: options.NATSStream},
	} {
		if strings.TrimSpace(required.value) == "" {
			return bootstrapOptions{}, fmt.Errorf("%s: required", required.flag)
		}
	}

	duration, err := parseDuration("--dispatch-timeout", c.DispatchTimeout)
	if err != nil {
		return bootstrapOptions{}, err
	}
	options.DispatchTimeout = duration
	return options, nil
}

func parseDuration(flag, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s: invalid duration %q", flag, value)
	}
	return duration, nil
}
