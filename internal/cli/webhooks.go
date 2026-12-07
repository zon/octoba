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

// WebhooksCmd adds the webhook subjects to the stream.
type WebhooksCmd struct {
	Namespace string `short:"n" default:"octoba" help:"Namespace holding the cluster config and webhooks ConfigMap."`
	NATSURL   string `name:"nats-url" help:"NATS URL for this command's connection. Defaults to the cluster config."`
}

func (c *WebhooksCmd) Run(app *App) error {
	options, err := c.options(app.Context)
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
	Context   string
	Namespace string
	NATSURL   string
}

func (c *WebhooksCmd) options(contextName string) (webhooksOptions, error) {
	options := webhooksOptions{
		Context:   contextName,
		Namespace: c.Namespace,
		NATSURL:   c.NATSURL,
	}
	if err := options.validate(); err != nil {
		return webhooksOptions{}, err
	}
	return options, nil
}

func (o webhooksOptions) validate() error {
	if strings.TrimSpace(o.Namespace) == "" {
		return fmt.Errorf("--namespace: required")
	}
	return nil
}

type webhooksPlan struct {
	Connection bootstrap.Connection
	Secret     *corev1.Secret
	Stream     string
	Subjects   []string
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
// renders the subjects before the caller changes the stream.
func planWebhooks(ctx context.Context, client kubernetes.Interface, options webhooksOptions) (*webhooksPlan, error) {
	configMaps := client.CoreV1().ConfigMaps(options.Namespace)
	configMap, err := configMaps.Get(ctx, webhooks.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("webhooks ConfigMap %q in namespace %q: %w", webhooks.ConfigMapName, options.Namespace, err)
	}

	config, err := webhooks.LoadConfigMap(configMap)
	if err != nil {
		return nil, err
	}

	cluster, err := apply.LoadClusterConfig(ctx, configMaps, options.Namespace)
	if err != nil {
		return nil, err
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		client.CoreV1().Secrets(options.Namespace),
		connectionURL(cluster.NATS.URL, options.NATSURL),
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

	return &webhooksPlan{
		Connection: connection,
		Secret:     secret,
		Stream:     cluster.NATS.Stream,
		Subjects:   config.StreamSubjects(),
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
	_, err := apply.AddStreamSubjects(
		ctx,
		stream,
		client.CoordinationV1().Leases(options.Namespace),
		options.Namespace,
		plan.Stream,
		plan.Subjects,
		apply.StreamLeaseOptions{Holder: webhooksLeaseHolder()},
	)
	return err
}

func webhooksLeaseHolder() string {
	return fmt.Sprintf("octoba-webhooks-%d", os.Getpid())
}
