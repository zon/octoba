package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// BootstrapCmd creates the cluster-wide Octoba resources.
type BootstrapCmd struct {
	Context          string `help:"Target this Kubernetes context."`
	Namespace        string `short:"n" default:"octoba" help:"Target this Kubernetes namespace."`
	NATSURL          string `name:"nats-url" required:"" help:"NATS URL."`
	NATSSecret       string `name:"nats-secret" default:"nats" help:"Existing Secret holding NATS credentials and TLS files."`
	NATSStream       string `name:"nats-stream" default:"octoba" help:"Name of the JetStream stream carrying application messages."`
	NATSMaxPayload   string `name:"nats-max-payload" help:"NATS maximum message payload. Defaults to the server value."`
	DispatchAttempts string `name:"dispatch-attempts" default:"5" help:"Dispatch attempt limit."`
	DispatchTimeout  string `name:"dispatch-timeout" default:"1h" help:"Terminal deadline for dispatch."`
	WorkflowTTL      string `name:"workflow-ttl" default:"168h" help:"Workflow retention after completion."`
	ImageRepository  string `name:"image-repository" required:"" help:"Dispatcher image repository."`
	ImageTag         string `name:"image-tag" required:"" help:"Dispatcher image tag."`
}

func (c *BootstrapCmd) Run() error {
	options, err := c.options()
	if err != nil {
		return err
	}

	client, err := kubernetesClient(options.Context)
	if err != nil {
		return err
	}
	return bootstrapCluster(context.Background(), client, options)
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

	if err := bootstrap.ValidateNATS(natsClient, options.NATSStream, options.DispatchTimeout); err != nil {
		return err
	}

	limits := bootstrap.Limits{
		NATSPayload:      bootstrap.PayloadLimit(natsClient, options.NATSMaxPayload),
		DispatchAttempts: options.DispatchAttempts,
		DispatchTimeout:  options.DispatchTimeout,
		WorkflowTTL:      options.WorkflowTTL,
	}

	configMap, err := bootstrap.RenderConfigMap(options.Namespace, connection, options.NATSStream, limits)
	if err != nil {
		return err
	}
	deployment, err := bootstrap.RenderDeployment(options.Namespace, connection, options.NATSStream, limits, options.ImageRepository, options.ImageTag)
	if err != nil {
		return err
	}

	serviceAccount := bootstrap.RenderServiceAccount(options.Namespace)
	clusterRole := bootstrap.RenderClusterRole()
	roleBinding := bootstrap.RenderRoleBinding(options.Namespace)

	if err := bootstrap.ApplyServiceAccount(ctx, client.CoreV1().ServiceAccounts(options.Namespace), serviceAccount); err != nil {
		return err
	}
	if err := bootstrap.ApplyClusterRole(ctx, client.RbacV1().ClusterRoles(), clusterRole); err != nil {
		return err
	}
	if err := bootstrap.ApplyRoleBinding(ctx, client.RbacV1().RoleBindings(options.Namespace), roleBinding); err != nil {
		return err
	}
	if err := bootstrap.ApplyConfigMap(ctx, client.CoreV1().ConfigMaps(options.Namespace), configMap); err != nil {
		return err
	}
	return bootstrap.ApplyDeployment(ctx, client.AppsV1().Deployments(options.Namespace), deployment)
}

func kubernetesClient(contextName string) (kubernetes.Interface, error) {
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		overrides,
	).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load Kubernetes config: %w", err)
	}

	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return client, nil
}

type bootstrapOptions struct {
	Context          string
	Namespace        string
	NATSURL          string
	NATSSecret       string
	NATSStream       string
	NATSMaxPayload   *resource.Quantity
	DispatchAttempts int
	DispatchTimeout  time.Duration
	WorkflowTTL      time.Duration
	ImageRepository  string
	ImageTag         string
}

func (c *BootstrapCmd) options() (bootstrapOptions, error) {
	options := bootstrapOptions{
		Context:         c.Context,
		Namespace:       c.Namespace,
		NATSURL:         c.NATSURL,
		NATSSecret:      c.NATSSecret,
		NATSStream:      c.NATSStream,
		ImageRepository: c.ImageRepository,
		ImageTag:        c.ImageTag,
	}

	for _, required := range []struct {
		flag  string
		value string
	}{
		{flag: "--namespace", value: options.Namespace},
		{flag: "--nats-url", value: options.NATSURL},
		{flag: "--nats-secret", value: options.NATSSecret},
		{flag: "--nats-stream", value: options.NATSStream},
		{flag: "--image-repository", value: options.ImageRepository},
		{flag: "--image-tag", value: options.ImageTag},
	} {
		if strings.TrimSpace(required.value) == "" {
			return bootstrapOptions{}, fmt.Errorf("%s: required", required.flag)
		}
	}

	payload, err := parseQuantity("--nats-max-payload", c.NATSMaxPayload)
	if err != nil {
		return bootstrapOptions{}, err
	}
	options.NATSMaxPayload = payload

	options.DispatchAttempts, err = parseCount("--dispatch-attempts", c.DispatchAttempts)
	if err != nil {
		return bootstrapOptions{}, err
	}

	options.DispatchTimeout, err = parseDuration("--dispatch-timeout", c.DispatchTimeout)
	if err != nil {
		return bootstrapOptions{}, err
	}

	options.WorkflowTTL, err = parseDuration("--workflow-ttl", c.WorkflowTTL)
	if err != nil {
		return bootstrapOptions{}, err
	}

	return options, nil
}

func parseCount(flag, value string) (int, error) {
	count, err := strconv.Atoi(value)
	if err != nil || count < 1 {
		return 0, fmt.Errorf("%s: invalid count %q", flag, value)
	}
	return count, nil
}

func parseDuration(flag, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s: invalid duration %q", flag, value)
	}
	return duration, nil
}

func parseQuantity(flag, value string) (*resource.Quantity, error) {
	if value == "" {
		return nil, nil
	}

	original := value
	value = strings.TrimSpace(value)
	// Kubernetes quantities use a lowercase k suffix, but NATS sizes commonly
	// spell kilobytes with an uppercase K.
	if strings.HasSuffix(value, "K") {
		value = strings.TrimSuffix(value, "K") + "k"
	}

	quantity, err := resource.ParseQuantity(value)
	if err != nil || quantity.Sign() <= 0 {
		return nil, fmt.Errorf("%s: invalid quantity %q", flag, original)
	}
	return &quantity, nil
}
