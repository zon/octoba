package dispatcher

import (
	"context"
	"fmt"
	"log"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

// Client is one connected NATS client and its JetStream context.
type Client struct {
	conn        *nats.Conn
	JetStream   JetStream
	Publisher   MessagePublisher
	Reconnected <-chan struct{}
	Closed      <-chan error
}

// Connect opens NATS and JetStream from the loaded settings and credentials.
func Connect(settings Settings, secret *corev1.Secret) (*Client, error) {
	if secret == nil {
		return nil, fmt.Errorf("NATS Secret is nil")
	}

	connection := bootstrap.Connection{
		URL:    settings.URL,
		Secret: secret.Name,
		Auth:   settings.Auth,
		TLS:    settings.TLS,
	}
	conn, jetstream, err := bootstrap.ConnectJetStream(connection, secret, "octoba-dispatcher")
	if err != nil {
		return nil, err
	}
	return newClient(conn, jetstream, nil), nil
}

// ConnectWhenReady opens NATS and JetStream from the loaded settings and
// credentials, retrying until NATS is reachable or the context ends.
func ConnectWhenReady(
	ctx context.Context,
	settings Settings,
	secret *corev1.Secret,
	logf func(string, ...any),
	extra ...nats.Option,
) (*Client, error) {
	if secret == nil {
		return nil, fmt.Errorf("NATS Secret is nil")
	}

	connection := bootstrap.Connection{
		URL:    settings.URL,
		Secret: secret.Name,
		Auth:   settings.Auth,
		TLS:    settings.TLS,
	}
	conn, jetstream, err := bootstrap.ConnectJetStreamWhenReady(
		ctx,
		connection,
		secret,
		"octoba-dispatcher",
		logf,
		extra...,
	)
	if err != nil {
		return nil, err
	}
	return newClient(conn, jetstream, logf), nil
}

func newClient(conn *nats.Conn, jetstream nats.JetStreamContext, logf func(string, ...any)) *Client {
	if logf == nil {
		logf = func(format string, values ...any) {
			log.Printf("gateway: "+format, values...)
		}
	}

	reconnected := make(chan struct{}, 1)
	closed := make(chan error, 1)
	bootstrap.LogConnectionEvents(
		conn,
		logf,
		nil,
		func() {
			select {
			case reconnected <- struct{}{}:
			default:
			}
		},
		func(err error) {
			select {
			case closed <- err:
			default:
			}
		},
	)

	return &Client{
		conn:        conn,
		JetStream:   jetStream{context: jetstream},
		Publisher:   jetStream{context: jetstream},
		Reconnected: reconnected,
		Closed:      closed,
	}
}

// Close closes the NATS connection.
func (c *Client) Close() {
	if c == nil || c.conn == nil {
		return
	}
	c.conn.Close()
}

// Connected reports whether the NATS connection is open.
func (c *Client) Connected() bool {
	if c == nil || c.conn == nil {
		return false
	}
	return c.conn.IsConnected()
}

// MaxPayload returns the connected server's maximum message payload.
func (c *Client) MaxPayload() int64 {
	if c == nil || c.conn == nil {
		return 0
	}
	return c.conn.MaxPayload()
}

type jetStream struct {
	context nats.JetStreamContext
}

func (j jetStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return j.context.StreamInfo(name, options...)
}

func (j jetStream) ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	return j.context.ConsumerInfo(stream, consumer, options...)
}

func (j jetStream) ConsumerNames(stream string, options ...nats.JSOpt) <-chan string {
	return j.context.ConsumerNames(stream, options...)
}

func (j jetStream) AddConsumer(stream string, config *nats.ConsumerConfig, options ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	return j.context.AddConsumer(stream, config, options...)
}

func (j jetStream) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	return j.context.DeleteConsumer(stream, consumer, options...)
}

func (j jetStream) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	return j.context.PublishMsg(message, options...)
}

func (j jetStream) PullSubscribe(subject, durable string, options ...nats.SubOpt) (PullSubscription, error) {
	return j.context.PullSubscribe(subject, durable, options...)
}

// KubernetesClient reads dispatcher ConfigMaps through a typed client bound to one namespace.
type KubernetesClient struct {
	ConfigMaps typedcorev1.ConfigMapInterface
	Namespace  string
}

// NewKubernetesClient returns a Kubernetes client for one namespace.
func NewKubernetesClient(configMaps typedcorev1.ConfigMapInterface, namespace string) *KubernetesClient {
	return &KubernetesClient{ConfigMaps: configMaps, Namespace: namespace}
}

// ListConfigMaps lists dispatcher ConfigMaps.
func (c *KubernetesClient) ListConfigMaps(ctx context.Context, options metav1.ListOptions) (*corev1.ConfigMapList, error) {
	if c == nil || c.ConfigMaps == nil {
		return nil, fmt.Errorf("list ConfigMaps: Kubernetes client is nil")
	}
	return c.ConfigMaps.List(ctx, options)
}

// WatchConfigMaps watches dispatcher ConfigMaps.
func (c *KubernetesClient) WatchConfigMaps(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
	if c == nil || c.ConfigMaps == nil {
		return nil, fmt.Errorf("watch ConfigMaps: Kubernetes client is nil")
	}
	return c.ConfigMaps.Watch(ctx, options)
}

// GetConfigMap reads one state ConfigMap.
func (c *KubernetesClient) GetConfigMap(ctx context.Context, namespace, name string) (*corev1.ConfigMap, error) {
	if c == nil || c.ConfigMaps == nil {
		return nil, fmt.Errorf("get ConfigMap: Kubernetes client is nil")
	}
	if namespace != c.Namespace {
		return nil, fmt.Errorf("get ConfigMap %q: namespace %q does not match client namespace %q", name, namespace, c.Namespace)
	}
	return c.ConfigMaps.Get(ctx, name, metav1.GetOptions{})
}

// CreateConfigMap creates one state ConfigMap.
func (c *KubernetesClient) CreateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	if c == nil || c.ConfigMaps == nil {
		return nil, fmt.Errorf("create ConfigMap: Kubernetes client is nil")
	}
	return c.ConfigMaps.Create(ctx, configMap, metav1.CreateOptions{})
}

// UpdateConfigMap updates one state ConfigMap.
func (c *KubernetesClient) UpdateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	if c == nil || c.ConfigMaps == nil {
		return nil, fmt.Errorf("update ConfigMap: Kubernetes client is nil")
	}
	return c.ConfigMaps.Update(ctx, configMap, metav1.UpdateOptions{})
}

// DeleteConfigMap deletes one state ConfigMap.
func (c *KubernetesClient) DeleteConfigMap(ctx context.Context, namespace, name string) error {
	if c == nil || c.ConfigMaps == nil {
		return fmt.Errorf("delete ConfigMap: Kubernetes client is nil")
	}
	if namespace != c.Namespace {
		return fmt.Errorf("delete ConfigMap %q: namespace %q does not match client namespace %q", name, namespace, c.Namespace)
	}
	return c.ConfigMaps.Delete(ctx, name, metav1.DeleteOptions{})
}
