package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

// WebhooksCmd deploys the webhook gateway.
type WebhooksCmd struct {
	Config          string `arg:"" help:"Webhooks config file."`
	Context         string `help:"Target this Kubernetes context."`
	Namespace       string `short:"n" default:"octoba" help:"Target this Kubernetes namespace."`
	ImageRepository string `name:"image-repository" required:"" help:"Webhook gateway image repository."`
	ImageTag        string `name:"image-tag" required:"" help:"Webhook gateway image tag."`
}

func (c *WebhooksCmd) Run() error {
	options, err := c.options()
	if err != nil {
		return err
	}

	client, err := kubernetesClient(options.Context)
	if err != nil {
		return err
	}
	return webhooksCluster(context.Background(), client, options)
}

type webhooksOptions struct {
	Config          string
	Context         string
	Namespace       string
	ImageRepository string
	ImageTag        string
}

func (c *WebhooksCmd) options() (webhooksOptions, error) {
	options := webhooksOptions{
		Config:          c.Config,
		Context:         c.Context,
		Namespace:       c.Namespace,
		ImageRepository: c.ImageRepository,
		ImageTag:        c.ImageTag,
	}
	if err := options.validate(); err != nil {
		return webhooksOptions{}, err
	}
	return options, nil
}

func (o webhooksOptions) validate() error {
	for _, required := range []struct {
		flag  string
		value string
	}{
		{flag: "config", value: o.Config},
		{flag: "--namespace", value: o.Namespace},
		{flag: "--image-repository", value: o.ImageRepository},
		{flag: "--image-tag", value: o.ImageTag},
	} {
		if strings.TrimSpace(required.value) == "" {
			return fmt.Errorf("%s: required", required.flag)
		}
	}
	return nil
}

type webhooksPlan struct {
	Connection bootstrap.Connection
	Secret     *corev1.Secret
	Stream     string
	Subjects   []string
	Resources  *webhooks.Resources
}

func webhooksCluster(ctx context.Context, client kubernetes.Interface, options webhooksOptions) error {
	return webhooksClusterWith(ctx, client, bootstrap.Connect, options)
}

func webhooksClusterWith(ctx context.Context, client kubernetes.Interface, connect natsConnector, options webhooksOptions) error {
	if err := options.validate(); err != nil {
		return err
	}

	plan, err := planWebhooks(ctx, client, options)
	if err != nil {
		return err
	}

	stream, err := connect(plan.Connection, plan.Secret)
	if err != nil {
		return err
	}
	defer stream.Close()

	return applyWebhooks(ctx, client, stream, plan, options)
}

// planWebhooks reads the config, cluster settings, and referenced Secrets and
// renders every resource before the caller changes anything in the cluster.
func planWebhooks(ctx context.Context, client kubernetes.Interface, options webhooksOptions) (*webhooksPlan, error) {
	config, err := webhooks.Load(options.Config)
	if err != nil {
		return nil, err
	}

	cluster, err := apply.LoadClusterConfig(ctx, client.CoreV1().ConfigMaps(options.Namespace), options.Namespace)
	if err != nil {
		return nil, err
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		client.CoreV1().Secrets(options.Namespace),
		cluster.NATS.URL,
		cluster.NATS.Secret,
	)
	if err != nil {
		return nil, err
	}

	secrets := client.CoreV1().Secrets(options.Namespace)
	if err := requireSecretKeys(ctx, secrets, options.Namespace, config.TLS.Secret, "tls.crt", "tls.key"); err != nil {
		return nil, err
	}
	for _, repo := range config.Repos {
		if err := requireSecretKeys(ctx, secrets, options.Namespace, repo.Secret, "secret"); err != nil {
			return nil, err
		}
	}

	resources, err := webhooks.RenderResources(
		options.Namespace,
		config,
		webhooks.NATSConfig{
			URL:     connection.URL,
			Secret:  connection.Secret,
			Auth:    connection.Auth,
			TLS:     connection.TLS,
			Stream:  cluster.NATS.Stream,
			Payload: cluster.Limits.NATSPayload,
		},
		options.ImageRepository+":"+options.ImageTag,
	)
	if err != nil {
		return nil, err
	}

	return &webhooksPlan{
		Connection: connection,
		Secret:     secret,
		Stream:     cluster.NATS.Stream,
		Subjects:   config.StreamSubjects(),
		Resources:  resources,
	}, nil
}

func requireSecretKeys(ctx context.Context, secrets typedcorev1.SecretInterface, namespace, name string, keys ...string) error {
	secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("Secret %q in namespace %q: %w", name, namespace, err)
	}
	for _, key := range keys {
		if len(secret.Data[key]) == 0 {
			return fmt.Errorf("Secret %q in namespace %q: missing key %q", name, namespace, key)
		}
	}
	return nil
}

func applyWebhooks(ctx context.Context, client kubernetes.Interface, stream apply.StreamClient, plan *webhooksPlan, options webhooksOptions) error {
	if _, err := apply.AddStreamSubjects(
		ctx,
		stream,
		client.CoordinationV1().Leases(options.Namespace),
		options.Namespace,
		plan.Stream,
		plan.Subjects,
		apply.StreamLeaseOptions{Holder: webhooksLeaseHolder()},
	); err != nil {
		return err
	}

	if err := bootstrap.ApplyConfigMap(ctx, client.CoreV1().ConfigMaps(options.Namespace), plan.Resources.ConfigMap); err != nil {
		return err
	}
	if err := bootstrap.ApplyDeployment(ctx, client.AppsV1().Deployments(options.Namespace), plan.Resources.Deployment); err != nil {
		return err
	}
	return webhooks.ApplyService(ctx, client.CoreV1().Services(options.Namespace), plan.Resources.Service)
}

func webhooksLeaseHolder() string {
	return fmt.Sprintf("octoba-webhooks-%d", os.Getpid())
}
