package cli

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
)

// GatewayCmd runs the webhook gateway.
type GatewayCmd struct {
	ConfigDir     string      `name:"config-dir" aliases:"config" default:"/etc/octoba" help:"Directory holding webhooks.yaml and routes.yaml."`
	CredentialDir string      `name:"credential-dir" aliases:"nats,nats-dir" default:"/etc/octoba/nats" help:"Directory holding the NATS credential."`
	TLSDir        string      `name:"tls-dir" aliases:"tls" default:"/etc/octoba/tls" help:"Directory holding tls.crt and tls.key."`
	SecretDir     string      `name:"secret-dir" aliases:"repos,repos-dir,secret,secrets" default:"/etc/octoba/repos" help:"Directory holding repo Secrets."`
	Listen        string      `default:":8443" help:"Address to listen on."`
	ReadyListen   string      `name:"ready-listen" default:":8081" help:"Address to listen on for readiness probes."`
	Logger        *log.Logger `kong:"-"`
}

func (c *GatewayCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return c.run(ctx)
}

func (c *GatewayCmd) run(ctx context.Context) error {
	settings, err := webhooks.LoadSettings(os.Getenv)
	if err != nil {
		return err
	}

	credentials, err := dispatcher.LoadCredentials(c.CredentialDir, settings.Auth, settings.TLS)
	if err != nil {
		return err
	}

	readyListener, err := net.Listen("tcp", c.ReadyListen)
	if err != nil {
		return fmt.Errorf("listen for readiness on %q: %w", c.ReadyListen, err)
	}
	defer readyListener.Close()

	var client atomic.Pointer[dispatcher.Client]
	ready := func() bool {
		connected := client.Load()
		return connected != nil && connected.Connected()
	}

	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()

	served := make(chan error, 2)
	go func() {
		served <- webhooks.ServeReady(serveCtx, readyListener, ready)
	}()
	go func() {
		served <- c.serveGateway(serveCtx, settings, credentials, &client)
	}()

	first := <-served
	stopServing()
	second := <-served
	if ctx.Err() != nil {
		return nil
	}
	if first != nil {
		return first
	}
	return second
}

func (c *GatewayCmd) serveGateway(
	ctx context.Context,
	settings webhooks.Settings,
	credentials *corev1.Secret,
	client *atomic.Pointer[dispatcher.Client],
) error {
	connected, err := dispatcher.ConnectWhenReady(ctx, dispatcher.Settings{
		URL:          settings.URL,
		Auth:         settings.Auth,
		TLS:          settings.TLS,
		Stream:       settings.Stream,
		PayloadLimit: settings.PayloadLimit,
	}, credentials, c.logf)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer connected.Close()

	payloadLimit := settings.PayloadLimit
	if payloadLimit <= 0 {
		payloadLimit = connected.MaxPayload()
	}

	gateway, err := webhooks.NewGateway(
		filepath.Join(c.ConfigDir, webhooks.ConfigFilename),
		c.TLSDir,
		c.SecretDir,
		connected.Publisher,
		payloadLimit,
		connected.Connected,
	)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", c.Listen, err)
	}
	defer listener.Close()

	client.Store(connected)
	defer client.Store(nil)

	return serveUntilConnectionCloses(ctx, connected.Closed, func(ctx context.Context) error {
		return gateway.Serve(ctx, listener)
	})
}

// serveUntilConnectionCloses serves the gateway until the context ends, serving
// fails, or its NATS connection closes for a reason retries cannot fix.
func serveUntilConnectionCloses(
	ctx context.Context,
	closed <-chan error,
	serve func(context.Context) error,
) error {
	serveCtx, stop := context.WithCancel(ctx)
	defer stop()

	lost := make(chan error, 1)
	go func() {
		select {
		case err := <-closed:
			lost <- err
			stop()
		case <-serveCtx.Done():
		}
	}()

	err := serve(serveCtx)
	select {
	case reason := <-lost:
		return fmt.Errorf("NATS connection closed: %w", reason)
	default:
		return err
	}
}

func (c *GatewayCmd) logf(format string, values ...any) {
	logger := c.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "octoba gateway: ", 0)
	}
	logger.Printf(format, values...)
}
