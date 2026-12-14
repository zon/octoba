package work

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
)

const defaultConnectTimeout = time.Minute

// Client is one connected NATS client and its JetStream context.
type Client struct {
	conn      *nats.Conn
	JetStream JetStream
	Publisher MessagePublisher
}

// Connect opens NATS and JetStream from the loaded settings and credentials,
// waiting up to one minute for NATS at startup.
func Connect(settings Settings, secret *corev1.Secret) (*Client, error) {
	return openClient(context.Background(), defaultConnectTimeout, nil, settings, secret)
}

// ConnectWhenReady opens NATS and JetStream from the loaded settings and
// credentials, waiting for NATS until the context ends.
func ConnectWhenReady(ctx context.Context, settings Settings, secret *corev1.Secret) (*Client, error) {
	if secret == nil {
		return nil, fmt.Errorf("NATS Secret is nil")
	}

	connection := bootstrap.Connection{
		URL:    settings.URL,
		Secret: secret.Name,
		Auth:   settings.Auth,
		TLS:    settings.TLS,
	}
	conn, jetstream, err := bootstrap.ConnectJetStreamWhenReady(ctx, connection, secret, "octoba-work", nil)
	if err != nil {
		return nil, err
	}

	return &Client{
		conn:      conn,
		JetStream: natsJetStream{context: jetstream},
		Publisher: natsJetStream{context: jetstream},
	}, nil
}

// Close closes the NATS connection.
func (c *Client) Close() {
	if c == nil || c.conn == nil {
		return
	}
	c.conn.Close()
}

type natsJetStream struct {
	context nats.JetStreamContext
}

func (j natsJetStream) GetMsg(stream string, sequence uint64, options ...nats.JSOpt) (*nats.RawStreamMsg, error) {
	return j.context.GetMsg(stream, sequence, options...)
}

func (j natsJetStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return j.context.StreamInfo(name, options...)
}

func (j natsJetStream) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	return j.context.PublishMsg(message, options...)
}
