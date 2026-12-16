//go:build seam

package webhooks

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

const gatewayTestConfig = `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
`

func TestGatewayServesSignedRequest(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	if err := os.WriteFile(configPath, []byte(gatewayTestConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeGatewayRoutes(t, dir, "github.zon/octoba.push")
	secretDir := filepath.Join(dir, "repos")
	writeRepoSecret(t, secretDir, "octoba-webhooks", testSecret)
	tlsDir := filepath.Join(dir, "tls")
	writeGatewayCertificate(t, tlsDir, 1)

	publisher := &fakeHandlerPublisher{}
	gateway, err := NewGateway(configPath, tlsDir, secretDir, publisher, 0)
	if err != nil {
		t.Fatalf("NewGateway() error = %v", err)
	}
	url := startGateway(t, gateway)

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	status := postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "push")
	if status != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", status, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Fatalf("publish calls = %d, want one", publisher.publishes)
	}

	message := publisher.messages[0]
	if message.Subject != "github.zon/octoba.push" {
		t.Errorf("subject = %q, want %q", message.Subject, "github.zon/octoba.push")
	}
	if string(message.Data) != body {
		t.Errorf("published data = %q, want %q", message.Data, body)
	}
	if got := message.Header.Get("X-GitHub-Event"); got != "push" {
		t.Errorf("X-GitHub-Event = %q, want %q", got, "push")
	}
}

func TestGatewayReturnsServiceUnavailableWhenNotReady(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	if err := os.WriteFile(configPath, []byte(gatewayTestConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeGatewayRoutes(t, dir, "github.zon/octoba.push")
	secretDir := filepath.Join(dir, "repos")
	writeRepoSecret(t, secretDir, "octoba-webhooks", testSecret)
	tlsDir := filepath.Join(dir, "tls")
	writeGatewayCertificate(t, tlsDir, 1)

	publisher := &fakeHandlerPublisher{}
	ready := false
	gateway, err := NewGateway(configPath, tlsDir, secretDir, publisher, 0, func() bool { return ready })
	if err != nil {
		t.Fatalf("NewGateway() error = %v", err)
	}
	url := startGateway(t, gateway)

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	if status := postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "push"); status != http.StatusServiceUnavailable {
		t.Errorf("signed push status = %d, want %d", status, http.StatusServiceUnavailable)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}

	if status := postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "issues.opened"); status != http.StatusAccepted {
		t.Errorf("ignored request status = %d, want %d", status, http.StatusAccepted)
	}

	ready = true
	if status := postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "push"); status != http.StatusAccepted {
		t.Errorf("signed push status when ready = %d, want %d", status, http.StatusAccepted)
	}
	if publisher.publishes != 1 {
		t.Errorf("publish calls = %d, want one", publisher.publishes)
	}
}

func TestGatewayReloadsOnInterval(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	if err := os.WriteFile(configPath, []byte(gatewayTestConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeGatewayRoutes(t, dir, "github.zon/octoba.push")
	secretDir := filepath.Join(dir, "repos")
	writeRepoSecret(t, secretDir, "octoba-webhooks", "old-secret")
	tlsDir := filepath.Join(dir, "tls")
	writeGatewayCertificate(t, tlsDir, 1)

	publisher := &fakeHandlerPublisher{}
	gateway, err := NewGateway(configPath, tlsDir, secretDir, publisher, 0)
	if err != nil {
		t.Fatalf("NewGateway() error = %v", err)
	}
	gateway.reloadInterval = 20 * time.Millisecond
	before := gateway.certificate.Load()
	url := startGateway(t, gateway)

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	if status := postWebhook(t, gatewayHTTPClient(), url, "old-secret", body, "push"); status != http.StatusAccepted {
		t.Fatalf("old secret status = %d, want %d", status, http.StatusAccepted)
	}

	writeRepoSecret(t, secretDir, "octoba-webhooks", "new-secret")
	writeGatewayCertificate(t, tlsDir, 2)

	waitFor(t, 3*time.Second, func() bool {
		return gateway.certificate.Load() != before &&
			postWebhook(t, gatewayHTTPClient(), url, "new-secret", body, "push") == http.StatusAccepted
	})

	if status := postWebhook(t, gatewayHTTPClient(), url, "old-secret", body, "push"); status != http.StatusUnauthorized {
		t.Errorf("old secret status = %d, want %d", status, http.StatusUnauthorized)
	}
}

func TestGatewayReloadsRoutesOnInterval(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	if err := os.WriteFile(configPath, []byte(gatewayTestConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeGatewayRoutes(t, dir, "github.zon/octoba.old")
	secretDir := filepath.Join(dir, "repos")
	writeRepoSecret(t, secretDir, "octoba-webhooks", testSecret)
	tlsDir := filepath.Join(dir, "tls")
	writeGatewayCertificate(t, tlsDir, 1)

	publisher := &fakeHandlerPublisher{}
	gateway, err := NewGateway(configPath, tlsDir, secretDir, publisher, 0)
	if err != nil {
		t.Fatalf("NewGateway() error = %v", err)
	}
	gateway.reloadInterval = 20 * time.Millisecond
	url := startGateway(t, gateway)

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	if status := postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "push"); status != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", status, http.StatusAccepted)
	}
	if publisher.publishes != 1 || publisher.messages[0].Subject != "github.zon/octoba.old" {
		t.Fatalf("published = %#v, want the old route subject", publisher.messages)
	}

	writeGatewayRoutes(t, dir, "github.zon/octoba.new")
	waitFor(t, 3*time.Second, func() bool {
		if postWebhook(t, gatewayHTTPClient(), url, testSecret, body, "push") != http.StatusAccepted {
			return false
		}
		subjects := publisher.subjects()
		return len(subjects) > 1 && subjects[len(subjects)-1] == "github.zon/octoba.new"
	})
}

func TestGatewayClosesServerWhenShutdownTimesOut(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFilename)
	if err := os.WriteFile(configPath, []byte(gatewayTestConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeGatewayRoutes(t, dir, "github.zon/octoba.push")
	secretDir := filepath.Join(dir, "repos")
	writeRepoSecret(t, secretDir, "octoba-webhooks", testSecret)
	tlsDir := filepath.Join(dir, "tls")
	writeGatewayCertificate(t, tlsDir, 1)

	release := make(chan struct{})
	defer close(release)
	publisher := &blockingHandlerPublisher{
		started: make(chan struct{}),
		release: release,
	}
	gateway, err := NewGateway(configPath, tlsDir, secretDir, publisher, 0)
	if err != nil {
		t.Fatalf("NewGateway() error = %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- gateway.Serve(ctx, listener)
	}()

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	request, err := http.NewRequest(http.MethodPost, "https://"+listener.Addr().String(), strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("X-Hub-Signature-256", sign(testSecret, body))
	request.Header.Set("X-GitHub-Event", "push")

	client := gatewayHTTPClient()
	client.Timeout = shutdownTimeout + 5*time.Second
	requestDone := make(chan error, 1)
	go func() {
		response, err := client.Do(request)
		if err == nil {
			response.Body.Close()
		}
		requestDone <- err
	}()

	<-publisher.started
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Serve() error = nil, want shutdown error")
		}
	case <-time.After(shutdownTimeout + 2*time.Second):
		t.Fatal("Serve() did not return after the shutdown timeout")
	}

	select {
	case err := <-requestDone:
		if err == nil {
			t.Error("in-flight request succeeded, want a closed connection")
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight request remained open after shutdown failed")
	}
}

type blockingHandlerPublisher struct {
	started chan struct{}
	release chan struct{}
}

func (p *blockingHandlerPublisher) PublishMsg(*nats.Msg, ...nats.PubOpt) (*nats.PubAck, error) {
	close(p.started)
	<-p.release
	return &nats.PubAck{}, nil
}

func startGateway(t *testing.T, gateway *Gateway) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- gateway.Serve(ctx, listener)
	}()

	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve() error = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Serve() did not shut down")
		}
	})

	return "https://" + listener.Addr().String()
}

func postWebhook(t *testing.T, client *http.Client, url, secret, body, event string) int {
	t.Helper()

	request, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("X-Hub-Signature-256", sign(secret, body))
	request.Header.Set("X-GitHub-Event", event)

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("send request: %v", err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func gatewayHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
}

func writeGatewayRoutes(t *testing.T, dir, subject string) {
	t.Helper()

	routes := `routes:
  - uri: github.com/zon/octoba
    webhooks:
      - subject: ` + subject + `
        events: [push]
`
	if err := os.WriteFile(filepath.Join(dir, RoutesConfigMapKey), []byte(routes), 0o600); err != nil {
		t.Fatalf("write routes: %v", err)
	}
}

func writeGatewayCertificate(t *testing.T, dir string, serial int64) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create TLS directory: %v", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := os.WriteFile(filepath.Join(dir, CertificateFile), certificate, 0o600); err != nil {
		t.Fatalf("write certificate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, KeyFile), privateKey, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met before the timeout")
}
