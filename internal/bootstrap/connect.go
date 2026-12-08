package bootstrap

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
	corev1 "k8s.io/api/core/v1"
)

type natsConnection struct {
	conn      *nats.Conn
	jetstream nats.JetStreamContext
}

func (c *natsConnection) ServerVersion() string {
	return c.conn.ConnectedServerVersion()
}

func (c *natsConnection) MaxPayload() int64 {
	return c.conn.MaxPayload()
}

func (c *natsConnection) StreamInfo(name string) (*nats.StreamInfo, error) {
	return c.jetstream.StreamInfo(name)
}

func (c *natsConnection) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return c.jetstream.UpdateStream(config, options...)
}

func (c *natsConnection) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	return c.jetstream.DeleteConsumer(stream, consumer, options...)
}

func (c *natsConnection) ConsumerInfo(
	stream string,
	consumer string,
	options ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	return c.jetstream.ConsumerInfo(stream, consumer, options...)
}

func (c *natsConnection) AddConsumer(
	stream string,
	config *nats.ConsumerConfig,
	options ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	return c.jetstream.AddConsumer(stream, config, options...)
}

func (c *natsConnection) Close() {
	c.conn.Close()
}

// Connect opens a NATS connection from a derived connection and its Secret.
func Connect(connection Connection, secret *corev1.Secret) (NATSClient, error) {
	conn, jetstream, err := ConnectJetStream(connection, secret, "octoba-bootstrap")
	if err != nil {
		return nil, err
	}
	return &natsConnection{conn: conn, jetstream: jetstream}, nil
}

// ConnectJetStream opens a NATS connection and returns its JetStream context.
func ConnectJetStream(connection Connection, secret *corev1.Secret, name string) (*nats.Conn, nats.JetStreamContext, error) {
	options, err := natsOptions(connection, secret, name)
	if err != nil {
		return nil, nil, fmt.Errorf("NATS Secret %q: %w", connection.Secret, err)
	}

	conn, err := nats.Connect(connection.URL, options...)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to NATS %q: %w", connection.URL, err)
	}

	jetstream, err := conn.JetStream()
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("create JetStream client: %w", err)
	}
	return conn, jetstream, nil
}

func natsOptions(connection Connection, secret *corev1.Secret, name string) ([]nats.Option, error) {
	options := []nats.Option{nats.Name(name)}

	switch connection.Auth {
	case AuthBasic:
		options = append(options, nats.UserInfo(string(secret.Data["username"]), string(secret.Data["password"])))
	case AuthToken:
		options = append(options, nats.Token(string(secret.Data["token"])))
	case AuthCredential:
		options = append(options, nats.UserCredentialBytes(secret.Data["creds"]))
	case AuthNKey:
		option, err := nkeyOption(secret.Data["nkey"])
		if err != nil {
			return nil, err
		}
		options = append(options, option)
	}

	if connection.TLS {
		config, err := tlsConfig(secret.Data)
		if err != nil {
			return nil, err
		}
		options = append(options, nats.Secure(config))
	}
	return options, nil
}

func nkeyOption(seed []byte) (nats.Option, error) {
	keyPair, err := parseNKeySeed(seed)
	if err != nil {
		return nil, fmt.Errorf("nkey: %w", err)
	}
	public, err := keyPair.PublicKey()
	keyPair.Wipe()
	if err != nil {
		return nil, fmt.Errorf("nkey: %w", err)
	}

	return nats.Nkey(public, func(nonce []byte) ([]byte, error) {
		keyPair, err := parseNKeySeed(seed)
		if err != nil {
			return nil, err
		}
		defer keyPair.Wipe()
		return keyPair.Sign(nonce)
	}), nil
}

func parseNKeySeed(seed []byte) (nkeys.KeyPair, error) {
	keyPair, err := nkeys.ParseDecoratedNKey(seed)
	if err == nil {
		return keyPair, nil
	}
	return nkeys.FromSeed(seed)
}

func tlsConfig(data map[string][]byte) (*tls.Config, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data["ca.crt"]) {
		return nil, fmt.Errorf("ca.crt: invalid certificate")
	}

	config := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	if cert, ok := data["tls.crt"]; ok {
		pair, err := tls.X509KeyPair(cert, data["tls.key"])
		if err != nil {
			return nil, fmt.Errorf("tls.crt and tls.key: %w", err)
		}
		config.Certificates = []tls.Certificate{pair}
	}
	return config, nil
}
