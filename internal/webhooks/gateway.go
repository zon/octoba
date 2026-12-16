package webhooks

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

const (
	// ConfigFilename is the webhooks config file under the config directory.
	ConfigFilename = "webhooks.yaml"
	// RoutesFilename is the webhook routes file under the config directory.
	RoutesFilename = RoutesConfigMapKey
	// CertificateFile is the TLS certificate file under the TLS directory.
	CertificateFile = "tls.crt"
	// KeyFile is the TLS private key file under the TLS directory.
	KeyFile = "tls.key"
	// DefaultReloadInterval is how often the gateway reloads its mounted files.
	DefaultReloadInterval = 5 * time.Second
)

const (
	shutdownTimeout   = 5 * time.Second
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 60 * time.Second
)

// Gateway serves the webhook handler over TLS and reloads its mounted files.
type Gateway struct {
	handler        *Handler
	configPath     string
	certDir        string
	secretDir      string
	reloadInterval time.Duration
	certificate    atomic.Pointer[tls.Certificate]
}

// NewGateway loads the config, repo Secrets, and certificate for the gateway.
func NewGateway(
	configPath, certDir, secretDir string,
	publisher MessagePublisher,
	payloadLimit int64,
	ready ...func() bool,
) (*Gateway, error) {
	snapshot, err := LoadSnapshot(configPath, secretDir)
	if err != nil {
		return nil, err
	}

	gateway := &Gateway{
		handler:        NewHandler(snapshot, publisher, payloadLimit, ready...),
		configPath:     configPath,
		certDir:        certDir,
		secretDir:      secretDir,
		reloadInterval: DefaultReloadInterval,
	}
	if err := gateway.loadCertificate(); err != nil {
		return nil, err
	}
	return gateway, nil
}

// TLSConfig returns the gateway TLS settings, which require TLS 1.2 or later.
func (g *Gateway) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			certificate := g.certificate.Load()
			if certificate == nil {
				return nil, errors.New("gateway: TLS certificate is not loaded")
			}
			return certificate, nil
		},
	}
}

// Reload reads the config, repo Secrets, and certificate again.
func (g *Gateway) Reload() error {
	if err := g.handler.Reload(g.configPath, g.secretDir); err != nil {
		return err
	}
	return g.loadCertificate()
}

// Serve listens for HTTPS requests until the context ends or the server fails.
func (g *Gateway) Serve(ctx context.Context, listener net.Listener) error {
	if listener == nil {
		return errors.New("gateway: listener is nil")
	}

	server := &http.Server{
		Handler:           g.handler,
		TLSConfig:         g.TLSConfig(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	served := make(chan error, 1)
	go func() {
		served <- server.ServeTLS(listener, "", "")
	}()

	interval := g.reloadInterval
	if interval <= 0 {
		interval = DefaultReloadInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			err := server.Shutdown(shutdown)
			cancel()
			if err != nil {
				_ = server.Close()
			}
			return err
		case err := <-served:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ticker.C:
			if err := g.Reload(); err != nil {
				fmt.Fprintf(os.Stderr, "octoba gateway: reload: %v\n", err)
			}
		}
	}
}

func (g *Gateway) loadCertificate() error {
	certificate, err := tls.LoadX509KeyPair(
		filepath.Join(g.certDir, CertificateFile),
		filepath.Join(g.certDir, KeyFile),
	)
	if err != nil {
		return fmt.Errorf("load gateway certificate: %w", err)
	}
	g.certificate.Store(&certificate)
	return nil
}
