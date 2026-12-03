package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/webhooks"
)

// GatewayCmd runs the webhook gateway.
type GatewayCmd struct {
	ConfigDir     string `name:"config-dir" aliases:"config" default:"/etc/octoba" help:"Directory holding webhooks.yaml."`
	CredentialDir string `name:"credential-dir" aliases:"nats,nats-dir" default:"/etc/octoba/nats" help:"Directory holding the NATS credential."`
	TLSDir        string `name:"tls-dir" aliases:"tls" default:"/etc/octoba/tls" help:"Directory holding tls.crt and tls.key."`
	SecretDir     string `name:"secret-dir" aliases:"repos,repos-dir,secret,secrets" default:"/etc/octoba/repos" help:"Directory holding repo Secrets."`
	Listen        string `default:":8443" help:"Address to listen on."`
}

func (c *GatewayCmd) Run() error {
	settings, err := webhooks.LoadSettings(os.Getenv)
	if err != nil {
		return err
	}

	credentials, err := dispatcher.LoadCredentials(c.CredentialDir, settings.Auth, settings.TLS)
	if err != nil {
		return err
	}

	client, err := dispatcher.Connect(dispatcher.Settings{
		URL:          settings.URL,
		Auth:         settings.Auth,
		TLS:          settings.TLS,
		Stream:       settings.Stream,
		PayloadLimit: settings.PayloadLimit,
	}, credentials)
	if err != nil {
		return err
	}
	defer client.Close()

	payloadLimit := settings.PayloadLimit
	if payloadLimit <= 0 {
		payloadLimit = client.MaxPayload()
	}

	gateway, err := webhooks.NewGateway(
		filepath.Join(c.ConfigDir, webhooks.ConfigFilename),
		c.TLSDir,
		c.SecretDir,
		client.Publisher,
		payloadLimit,
	)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", c.Listen, err)
	}
	defer listener.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return gateway.Serve(ctx, listener)
}
