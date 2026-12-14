package cli

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestGatewayMissingSettingExitsNonZero(t *testing.T) {
	t.Setenv(bootstrap.EnvNATSURL, "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{"gateway"}, &stdout, &stderr)

	if code == 0 {
		t.Fatalf("Run() = 0, want non-zero")
	}
	if !strings.Contains(stderr.String(), bootstrap.EnvNATSURL) {
		t.Errorf("error does not name %q:\n%s", bootstrap.EnvNATSURL, stderr.String())
	}
}

func TestGatewayWaitsForNATSAtStartup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	t.Setenv(bootstrap.EnvNATSURL, "nats://"+address)
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("secret"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}

	logs := &gatewayLogBuffer{}
	command := GatewayCmd{
		CredentialDir: dir,
		ReadyListen:   freeGatewayAddress(t, address),
		Logger:        log.New(logs, "octoba gateway: ", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- command.run(ctx)
	}()

	waitForGatewayLog(t, logs, "waiting for NATS")
	select {
	case err := <-done:
		t.Fatalf("run() error = %v, want it to keep waiting while NATS is down", err)
	case <-time.After(100 * time.Millisecond):
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run() error = %v, want a clean stop during the wait", err)
		}
	case <-time.After(time.Second):
		t.Fatal("run() did not stop after its context was cancelled")
	}
}

func TestGatewayServesReadinessWhileWaitingForNATS(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	t.Setenv(bootstrap.EnvNATSURL, "nats://"+address)
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("secret"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}

	readyAddress := freeGatewayAddress(t, address)
	logs := &gatewayLogBuffer{}
	command := GatewayCmd{
		CredentialDir: dir,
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
	waitForGatewayReadyStatus(t, "http://"+readyAddress+"/readyz", http.StatusServiceUnavailable)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run() error = %v, want a clean stop during the wait", err)
		}
	case <-time.After(time.Second):
		t.Fatal("run() did not stop after its context was cancelled")
	}
}

func TestGatewayRejectsInvalidNATSSecretWithoutRetrying(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	t.Setenv(bootstrap.EnvNATSURL, "nats://"+address)
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	dir := t.TempDir()
	for name, value := range map[string]string{
		"token":    "secret",
		"username": "octoba",
		"password": "secret",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	logs := &gatewayLogBuffer{}
	command := GatewayCmd{
		CredentialDir: dir,
		Logger:        log.New(logs, "octoba gateway: ", 0),
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = command.run(ctx)
	if err == nil || !strings.Contains(err.Error(), "multiple auth methods") {
		t.Fatalf("run() error = %v, want the invalid Secret reason", err)
	}
	if strings.Contains(logs.String(), "waiting for NATS") {
		t.Errorf("run() retried an invalid Secret:\n%s", logs.String())
	}
}

func TestGatewayExitsWhenNATSConnectionCloses(t *testing.T) {
	closed := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serveUntilConnectionCloses(ctx, closed, func(serveCtx context.Context) error {
			close(started)
			<-serveCtx.Done()
			return nil
		})
	}()

	<-started
	closed <- errors.New("nats: authorization violation")

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("error = nil, want a non-zero exit")
		}
		if !strings.Contains(err.Error(), "NATS connection closed") {
			t.Errorf("error does not say the connection closed: %v", err)
		}
		if !strings.Contains(err.Error(), "authorization") {
			t.Errorf("error does not name the reason: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not stop after the NATS connection closed")
	}
}

func TestGatewayUsesCredentialDir(t *testing.T) {
	t.Setenv(bootstrap.EnvNATSURL, "nats://127.0.0.1:4222")
	t.Setenv(bootstrap.EnvNATSAuth, string(bootstrap.AuthToken))
	t.Setenv(bootstrap.EnvNATSTLS, "false")
	t.Setenv(bootstrap.EnvNATSStream, "orders")

	dir := t.TempDir()
	command := GatewayCmd{CredentialDir: dir}
	err := command.Run()
	if err == nil {
		t.Fatal("Run() error = nil, want a missing credential error")
	}
	if !strings.Contains(err.Error(), filepath.Join(dir, "token")) {
		t.Errorf("error does not use the configured credential directory:\n%v", err)
	}
}

type gatewayLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *gatewayLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *gatewayLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func waitForGatewayLog(t *testing.T, logs *gatewayLogBuffer, text string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if strings.Contains(logs.String(), text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("log does not contain %q:\n%s", text, logs.String())
		}
		time.Sleep(time.Millisecond)
	}
}

func freeGatewayAddress(t *testing.T, avoid string) string {
	t.Helper()

	for {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		address := listener.Addr().String()
		listener.Close()
		if address != avoid {
			return address
		}
	}
}

func waitForGatewayReadyStatus(t *testing.T, url string, want int) {
	t.Helper()

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, err := client.Get(url)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s status did not become %d", url, want)
		}
		time.Sleep(time.Millisecond)
	}
}
