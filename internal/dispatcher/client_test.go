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
	corev1 "k8s.io/api/core/v1"
)

func TestGatewayLogsNATSDisconnectAndReconnect(t *testing.T) {
	server := startClientTestNATS(t, -1)
	port := server.Addr().(*net.TCPAddr).Port
	logs := &clientLogBuffer{}
	logger := log.New(logs, "octoba gateway: ", 0)

	client, err := ConnectWhenReady(
		context.Background(),
		Settings{URL: server.ClientURL()},
		&corev1.Secret{},
		logger.Printf,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)

	shortenClientReconnectDelay(client.conn)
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
		Settings{URL: server.ClientURL()},
		&corev1.Secret{},
		logger.Printf,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)
	shortenClientReconnectDelay(client.conn)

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
		Settings{URL: server.ClientURL()},
		&corev1.Secret{},
		nil,
	)
	if err != nil {
		t.Fatalf("ConnectWhenReady() error = %v", err)
	}
	t.Cleanup(client.Close)
	shortenClientReconnectDelay(client.conn)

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
		Username:  "octoba",
		Password:  "secret",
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

func shortenClientReconnectDelay(conn *nats.Conn) {
	conn.Opts.ReconnectWait = time.Millisecond
	conn.Opts.ReconnectJitter = time.Millisecond
	conn.Opts.ReconnectJitterTLS = time.Millisecond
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
