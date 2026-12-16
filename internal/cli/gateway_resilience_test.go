package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
)

const gatewayResilienceSecret = "gateway-resilience-secret"

func TestGatewayStartsWhileNATSIsDownAndRecovers(t *testing.T) {
	natsAddress := freeGatewayAddress(t, "")
	storeDir := t.TempDir()
	gatewayAddress := freeGatewayAddress(t, natsAddress)
	readyAddress := freeGatewayAddress(t, natsAddress)

	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	credentialDir := filepath.Join(dir, "credentials")
	tlsDir := filepath.Join(dir, "tls")
	secretDir := filepath.Join(dir, "secrets")
	writeGatewayResilienceFiles(t, configDir, credentialDir, tlsDir, secretDir)

	t.Setenv(bootstrap.EnvNATSURL, "nats://"+natsAddress)
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	logs := &gatewayLogBuffer{}
	command := GatewayCmd{
		ConfigDir:     configDir,
		CredentialDir: credentialDir,
		TLSDir:        tlsDir,
		SecretDir:     secretDir,
		Listen:        gatewayAddress,
		ReadyListen:   readyAddress,
		Logger:        log.New(logs, "octoba gateway: ", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- command.run(ctx)
	}()

	waitForGatewayLog(t, logs, "waiting for NATS")
	readyURL := "http://" + readyAddress + webhooks.ReadyPath
	waitForGatewayReadyStatus(t, readyURL, http.StatusServiceUnavailable)

	server := startGatewayResilienceNATS(t, natsAddress, storeDir, "token", "secret")
	addGatewayResilienceStream(t, server.ClientURL(), "token", "secret", "orders")

	waitForGatewayReadyStatus(t, readyURL, http.StatusOK)

	body := `{"repository":{"html_url":"https://github.com/zon/octoba"}}`
	gatewayURL := "https://" + gatewayAddress + "/"
	if status := postGatewayResilienceWebhook(t, gatewayURL, body, "push"); status != http.StatusAccepted {
		t.Fatalf("signed push status = %d, want %d", status, http.StatusAccepted)
	}
	if count := gatewayStreamMessageCount(t, server.ClientURL(), "token", "secret", "orders"); count != 1 {
		t.Errorf("stream messages = %d, want 1", count)
	}

	server.Shutdown()
	waitForGatewayReadyStatus(t, readyURL, http.StatusServiceUnavailable)

	if status := postGatewayResilienceWebhook(t, gatewayURL, body, "push"); status != http.StatusServiceUnavailable {
		t.Errorf("signed push during the outage status = %d, want %d", status, http.StatusServiceUnavailable)
	}
	if status := postGatewayResilienceWebhook(t, gatewayURL, body, ""); status != http.StatusAccepted {
		t.Errorf("ignored request during the outage status = %d, want %d", status, http.StatusAccepted)
	}

	server = startGatewayResilienceNATS(t, natsAddress, storeDir, "token", "secret")
	waitForGatewayReadyStatus(t, readyURL, http.StatusOK)

	if status := postGatewayResilienceWebhook(t, gatewayURL, body, "push"); status != http.StatusAccepted {
		t.Errorf("signed push after the outage status = %d, want %d", status, http.StatusAccepted)
	}
	if count := gatewayStreamMessageCount(t, server.ClientURL(), "token", "secret", "orders"); count != 2 {
		t.Errorf("stream messages after the outage = %d, want 2", count)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run() error = %v, want a clean stop", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run() did not stop after its context was cancelled")
	}
}

func TestGatewayExitsWhenNATSAuthenticationFails(t *testing.T) {
	natsAddress := freeGatewayAddress(t, "")
	storeDir := t.TempDir()
	gatewayAddress := freeGatewayAddress(t, natsAddress)
	readyAddress := freeGatewayAddress(t, natsAddress)

	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	credentialDir := filepath.Join(dir, "credentials")
	tlsDir := filepath.Join(dir, "tls")
	secretDir := filepath.Join(dir, "secrets")
	writeGatewayResilienceFiles(t, configDir, credentialDir, tlsDir, secretDir)

	t.Setenv(bootstrap.EnvNATSURL, "nats://"+natsAddress)
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	logs := &gatewayLogBuffer{}
	command := GatewayCmd{
		ConfigDir:     configDir,
		CredentialDir: credentialDir,
		TLSDir:        tlsDir,
		SecretDir:     secretDir,
		Listen:        gatewayAddress,
		ReadyListen:   readyAddress,
		Logger:        log.New(logs, "octoba gateway: ", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- command.run(ctx)
	}()

	waitForGatewayLog(t, logs, "waiting for NATS")
	server := startGatewayResilienceNATS(t, natsAddress, storeDir, "token", "secret")
	addGatewayResilienceStream(t, server.ClientURL(), "token", "secret", "orders")
	waitForGatewayReadyStatus(t, "http://"+readyAddress+webhooks.ReadyPath, http.StatusOK)

	server.Shutdown()
	startGatewayResilienceNATS(t, natsAddress, storeDir, "user", "secret")

	select {
	case err := <-done:
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "authorization") {
			t.Fatalf("run() error = %v, want the authorization failure", err)
		}
		if !strings.Contains(logs.String(), "NATS connection closed:") {
			t.Errorf("logs do not report the permanent close:\n%s", logs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("gateway did not exit after NATS rejected its credential")
	}
}

func writeGatewayResilienceFiles(t *testing.T, configDir, credentialDir, tlsDir, secretDir string) {
	t.Helper()

	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
`
	if err := os.WriteFile(filepath.Join(configDir, webhooks.ConfigFilename), []byte(config), 0o600); err != nil {
		t.Fatalf("write webhooks config: %v", err)
	}
	routes := `routes:
  - uri: github.com/zon/octoba
    webhooks:
      - subject: github.zon/octoba.push
        events: [push]
`
	if err := os.WriteFile(filepath.Join(configDir, webhooks.RoutesConfigMapKey), []byte(routes), 0o600); err != nil {
		t.Fatalf("write webhook routes: %v", err)
	}

	if err := os.MkdirAll(credentialDir, 0o700); err != nil {
		t.Fatalf("create credential directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(credentialDir, "token"), []byte("secret"), 0o600); err != nil {
		t.Fatalf("write NATS credential: %v", err)
	}

	repoSecretDir := filepath.Join(secretDir, "octoba-webhooks")
	if err := os.MkdirAll(repoSecretDir, 0o700); err != nil {
		t.Fatalf("create repo secret directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoSecretDir, "secret"), []byte(gatewayResilienceSecret), 0o600); err != nil {
		t.Fatalf("write repo secret: %v", err)
	}

	writeGatewayResilienceCertificate(t, tlsDir)
}

func writeGatewayResilienceCertificate(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create TLS directory: %v", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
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

	if err := os.WriteFile(filepath.Join(dir, webhooks.CertificateFile), certificate, 0o600); err != nil {
		t.Fatalf("write certificate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, webhooks.KeyFile), privateKey, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

func startGatewayResilienceNATS(t *testing.T, address, storeDir, auth, value string) *natsserver.Server {
	t.Helper()

	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatalf("split NATS address %q: %v", address, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse NATS port %q: %v", portText, err)
	}

	options := &natsserver.Options{
		Host:      "127.0.0.1",
		Port:      port,
		JetStream: true,
		StoreDir:  storeDir,
		NoLog:     true,
		NoSigs:    true,
	}
	switch auth {
	case "token":
		options.Authorization = value
	case "user":
		options.Username = "octoba"
		options.Password = value
	}
	server, err := natsserver.NewServer(options)
	if err != nil {
		t.Fatalf("create NATS server: %v", err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		t.Fatal("NATS server did not become ready")
	}
	t.Cleanup(server.Shutdown)
	return server
}

func addGatewayResilienceStream(t *testing.T, url, auth, value, stream string) {
	t.Helper()

	connection := gatewayResilienceConnection(t, url, auth, value)
	defer connection.Close()

	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	if _, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     stream,
		Subjects: []string{"github.>"},
	}); err != nil {
		t.Fatalf("add stream %q: %v", stream, err)
	}
}

func gatewayStreamMessageCount(t *testing.T, url, auth, value, stream string) uint64 {
	t.Helper()

	connection := gatewayResilienceConnection(t, url, auth, value)
	defer connection.Close()

	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	info, err := jetstream.StreamInfo(stream)
	if err != nil {
		t.Fatalf("read stream %q: %v", stream, err)
	}
	return info.State.Msgs
}

func gatewayResilienceConnection(t *testing.T, url, auth, value string) *nats.Conn {
	t.Helper()

	options := []nats.Option{nats.Timeout(5 * time.Second)}
	switch auth {
	case "token":
		options = append(options, nats.Token(value))
	case "user":
		options = append(options, nats.UserInfo("octoba", value))
	}
	connection, err := nats.Connect(url, options...)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	return connection
}

func postGatewayResilienceWebhook(t *testing.T, url, body, event string) int {
	t.Helper()

	request, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("X-Hub-Signature-256", gatewayResilienceSignature(body))
	if event != "" {
		request.Header.Set("X-GitHub-Event", event)
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("send request: %v", err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func gatewayResilienceSignature(body string) string {
	mac := hmac.New(sha256.New, []byte(gatewayResilienceSecret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
