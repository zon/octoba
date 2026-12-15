package dispatcher

import (
	"context"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestGatewayLogsNATSDisconnectAndReconnect(t *testing.T) {
	server := startClientTestNATS(t, -1)
	port := server.Addr().(*net.TCPAddr).Port
	logs := &clientLogBuffer{}
	logger := log.New(logs, "octoba gateway: ", 0)

	client, err := ConnectWhenReady(
		context.Background(),
		Settings{URL: server.ClientURL(), Auth: bootstrap.AuthBasic},
		clientTestAuthSecret(),
		logger.Printf,
		fastClientReconnectOptions()...,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)

	server.Shutdown()
	waitForClientConnection(t, client.conn, false)
	waitForClientLog(t, logs, "NATS disconnected")

	server = startClientTestNATS(t, port)
	waitForClientConnection(t, client.conn, true)
	waitForClientLog(t, logs, "NATS reconnected")

	if got := strings.Count(logs.String(), "NATS disconnected"); got != 1 {
		t.Errorf("disconnect log lines = %d, want one", got)
	}
	if got := strings.Count(logs.String(), "NATS reconnected"); got != 1 {
		t.Errorf("reconnect log lines = %d, want one", got)
	}
	if !strings.Contains(logs.String(), "NATS disconnected: ") {
		t.Errorf("disconnect log does not name the reason:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "NATS reconnected to "+server.ClientURL()) {
		t.Errorf("reconnect log does not name the server:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "octoba gateway:") {
		t.Errorf("logs do not name the gateway:\n%s", logs.String())
	}

	client.Close()
	time.Sleep(20 * time.Millisecond)
	if got := strings.Count(logs.String(), "NATS disconnected"); got != 1 {
		t.Errorf("closing the client logged a disconnect: %d lines", got)
	}
}

func TestGatewayClientReportsPermanentConnectionClose(t *testing.T) {
	server := startClientTestNATS(t, -1)
	port := server.Addr().(*net.TCPAddr).Port
	logs := &clientLogBuffer{}
	logger := log.New(logs, "octoba gateway: ", 0)

	client, err := ConnectWhenReady(
		context.Background(),
		Settings{URL: server.ClientURL(), Auth: bootstrap.AuthBasic},
		clientTestAuthSecret(),
		logger.Printf,
		fastClientReconnectOptions()...,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)

	server.Shutdown()
	startClientAuthNATS(t, port)

	select {
	case err := <-client.Closed:
		if !strings.Contains(strings.ToLower(err.Error()), "authorization") {
			t.Errorf("closed reason = %v, want an authorization failure", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("connection did not close; connected = %t, last error = %v", client.conn.IsConnected(), client.conn.LastError())
	}

	if !strings.Contains(logs.String(), "octoba gateway: NATS connection closed: ") {
		t.Errorf("close log does not name the gateway and reason:\n%s", logs.String())
	}
}

func TestGatewayClientReportsConnectionState(t *testing.T) {
	server := startClientTestNATS(t, -1)
	port := server.Addr().(*net.TCPAddr).Port

	client, err := ConnectWhenReady(
		context.Background(),
		Settings{URL: server.ClientURL(), Auth: bootstrap.AuthBasic},
		clientTestAuthSecret(),
		nil,
		fastClientReconnectOptions()...,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)

	if !client.Connected() {
		t.Fatal("Connected() = false, want true with an open connection")
	}

	server.Shutdown()
	waitForClientConnection(t, client.conn, false)
	if client.Connected() {
		t.Error("Connected() = true, want false during an outage")
	}

	server = startClientTestNATS(t, port)
	waitForClientConnection(t, client.conn, true)
	if !client.Connected() {
		t.Error("Connected() = false, want true after the connection returns")
	}
}

func TestKubernetesClientRejectsMismatchedNamespace(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "state", Namespace: "bound"},
	})
	kube := NewKubernetesClient(client.CoreV1().ConfigMaps("bound"), "bound")
	ctx := context.Background()

	if _, err := kube.GetConfigMap(ctx, "other", "state"); err == nil || !strings.Contains(err.Error(), "does not match client namespace") {
		t.Errorf("GetConfigMap() error = %v, want namespace mismatch", err)
	}
	if err := kube.DeleteConfigMap(ctx, "other", "state"); err == nil || !strings.Contains(err.Error(), "does not match client namespace") {
		t.Errorf("DeleteConfigMap() error = %v, want namespace mismatch", err)
	}

	configMap, err := kube.GetConfigMap(ctx, "bound", "state")
	if err != nil {
		t.Fatalf("GetConfigMap() error = %v", err)
	}
	if configMap.Name != "state" {
		t.Errorf("GetConfigMap() name = %q, want %q", configMap.Name, "state")
	}
	if err := kube.DeleteConfigMap(ctx, "bound", "state"); err != nil {
		t.Fatalf("DeleteConfigMap() error = %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps("bound").Get(ctx, "state", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("state ConfigMap after delete error = %v, want not found", err)
	}
}

func startClientTestNATS(t *testing.T, port int) *natsserver.Server {
	t.Helper()

	server, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      port,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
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

func startClientAuthNATS(t *testing.T, port int) *natsserver.Server {
	t.Helper()

	server, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      port,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
		Username:  "other",
		Password:  "other",
	})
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

func clientTestAuthSecret() *corev1.Secret {
	return &corev1.Secret{Data: map[string][]byte{
		"username": []byte("octoba"),
		"password": []byte("secret"),
	}}
}

func fastClientReconnectOptions() []nats.Option {
	return []nats.Option{
		nats.ReconnectWait(time.Millisecond),
		nats.ReconnectJitter(time.Millisecond, time.Millisecond),
	}
}

func waitForClientConnection(t *testing.T, conn *nats.Conn, connected bool) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for conn.IsConnected() != connected {
		if time.Now().After(deadline) {
			t.Fatalf("connection connected = %t, want %t", conn.IsConnected(), connected)
		}
		time.Sleep(time.Millisecond)
	}
}

type clientLogBuffer struct {
	mu     sync.Mutex
	buffer strings.Builder
}

func (b *clientLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *clientLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func waitForClientLog(t *testing.T, logs *clientLogBuffer, text string) {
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
