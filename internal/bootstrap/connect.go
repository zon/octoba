package bootstrap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
	corev1 "k8s.io/api/core/v1"
)

const defaultConnectRetryDelay = 2 * time.Second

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
func ConnectJetStream(connection Connection, secret *corev1.Secret, name string, extra ...nats.Option) (*nats.Conn, nats.JetStreamContext, error) {
	if err := checkNATSURL(connection.URL); err != nil {
		return nil, nil, err
	}
	options, err := natsOptions(connection, secret, name, extra...)
	if err != nil {
		return nil, nil, fmt.Errorf("NATS Secret %q: %w", connection.Secret, err)
	}

	conn, err := nats.Connect(connection.URL, options...)
	if err != nil {
		return nil, nil, fmt.Errorf(
			"connect to NATS %q: %w",
			redactURL(connection.URL),
			redactURLError(err, connection.URL),
		)
	}
	return jetStreamConnection(conn)
}

// ConnectJetStreamWhenReady opens a NATS connection and returns its JetStream
// context. While NATS is unreachable it retries and logs that it is waiting,
// until the connection opens or the context ends.
func ConnectJetStreamWhenReady(
	ctx context.Context,
	connection Connection,
	secret *corev1.Secret,
	name string,
	logf func(string, ...any),
	extra ...nats.Option,
) (*nats.Conn, nats.JetStreamContext, error) {
	if err := checkNATSURL(connection.URL); err != nil {
		return nil, nil, err
	}
	options, err := natsOptions(connection, secret, name, extra...)
	if err != nil {
		return nil, nil, fmt.Errorf("NATS Secret %q: %w", connection.Secret, err)
	}

	conn, err := connectWithRetry(
		ctx,
		connection.URL,
		options,
		defaultConnectRetryDelay,
		logf,
		nats.Connect,
	)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf(
			"connect to NATS %q: %w",
			redactURL(connection.URL),
			redactURLError(err, connection.URL),
		)
	}
	return jetStreamConnection(conn)
}

func jetStreamConnection(conn *nats.Conn) (*nats.Conn, nats.JetStreamContext, error) {
	jetstream, err := conn.JetStream()
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("create JetStream client: %w", err)
	}
	return conn, jetstream, nil
}

func connectWithRetry(
	ctx context.Context,
	url string,
	options []nats.Option,
	delay time.Duration,
	logf func(string, ...any),
	connect func(string, ...nats.Option) (*nats.Conn, error),
) (*nats.Conn, error) {
	if delay <= 0 {
		delay = defaultConnectRetryDelay
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		conn, err := connect(url, options...)
		if err == nil {
			return conn, nil
		}
		if permanentConnectError(err) {
			return nil, redactURLError(err, url)
		}

		logWait(logf, "waiting for NATS at %q: %v", redactURL(url), redactURLError(err, url))

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func permanentConnectError(err error) bool {
	if errors.Is(err, nats.ErrAuthorization) ||
		errors.Is(err, nats.ErrAuthExpired) ||
		errors.Is(err, nats.ErrAuthRevoked) ||
		errors.Is(err, nats.ErrTLS) ||
		errors.Is(err, nats.ErrSecureConnWanted) {
		return true
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

func checkNATSURL(raw string) error {
	if _, err := url.Parse(raw); err != nil {
		return fmt.Errorf("connect to NATS %q: %w", redactURL(raw), redactURLError(err, raw))
	}
	return nil
}

func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "***"
	}
	if parsed.User == nil {
		return raw
	}
	parsed.User = nil
	return parsed.String()
}

func redactURLError(err error, rawURL string) error {
	if err == nil {
		return nil
	}
	message := strings.ReplaceAll(err.Error(), rawURL, redactURL(rawURL))
	if message == err.Error() {
		return err
	}
	return redactedError{err: err, message: message}
}

type redactedError struct {
	err     error
	message string
}

func (e redactedError) Error() string {
	return e.message
}

func (e redactedError) Unwrap() error {
	return e.err
}

func logWait(logf func(string, ...any), format string, values ...any) {
	if logf == nil {
		log.Printf(format, values...)
		return
	}
	logf(format, values...)
}

// LogConnectionEvents logs one line for each NATS disconnect, reconnect, and
// permanent close, then calls the matching handler when one is set.
func LogConnectionEvents(
	conn *nats.Conn,
	logf func(string, ...any),
	disconnected func(error),
	reconnected func(),
	closed func(error),
) {
	conn.SetDisconnectErrHandler(func(conn *nats.Conn, err error) {
		logWait(logf, "NATS disconnected: %s", connectionReason(conn, err))
		if disconnected != nil {
			disconnected(err)
		}
	})
	conn.SetReconnectHandler(func(conn *nats.Conn) {
		logWait(logf, "NATS reconnected to %s", redactURL(conn.ConnectedUrl()))
		if reconnected != nil {
			reconnected()
		}
	})
	conn.SetClosedHandler(func(conn *nats.Conn) {
		err := connectionError(conn, nil)
		logWait(logf, "NATS connection closed: %s", err)
		if closed != nil {
			closed(err)
		}
	})
}

func connectionReason(conn *nats.Conn, err error) string {
	return connectionError(conn, err).Error()
}

func connectionError(conn *nats.Conn, err error) error {
	if err == nil {
		err = conn.LastError()
	}
	if err == nil {
		return errors.New("connection lost")
	}
	return err
}

func natsOptions(connection Connection, secret *corev1.Secret, name string, extra ...nats.Option) ([]nats.Option, error) {
	if secret == nil {
		return nil, errors.New("NATS Secret is nil")
	}
	options := []nats.Option{
		nats.Name(name),
		// Never give up reconnecting because NATS stays down.
		nats.MaxReconnects(-1),
		// Closing our own connection is not an outage worth logging.
		nats.NoCallbacksAfterClientClose(),
	}

	switch connection.Auth {
	case AuthBasic:
		options = append(options, nats.UserInfo(string(secret.Data["username"]), string(secret.Data["password"])))
	case AuthToken:
		options = append(options, nats.Token(string(secret.Data["token"])))
	case AuthCredential:
		option, err := credentialOption(secret.Data["creds"])
		if err != nil {
			return nil, err
		}
		options = append(options, option)
	case AuthNKey:
		option, err := nkeyOption(secret.Data["nkey"])
		if err != nil {
			return nil, err
		}
		options = append(options, option)
	default:
		return nil, fmt.Errorf("NATS auth method %q: unsupported", connection.Auth)
	}

	if connection.TLS {
		config, err := tlsConfig(secret.Data)
		if err != nil {
			return nil, err
		}
		options = append(options, nats.Secure(config))
	}
	return append(options, extra...), nil
}

func credentialOption(data []byte) (nats.Option, error) {
	if _, err := nkeys.ParseDecoratedJWT(data); err != nil {
		return nil, fmt.Errorf("creds: %w", err)
	}
	keyPair, err := nkeys.ParseDecoratedNKey(data)
	if err != nil {
		return nil, fmt.Errorf("creds: %w", err)
	}
	keyPair.Wipe()
	return nats.UserCredentialBytes(data), nil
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
