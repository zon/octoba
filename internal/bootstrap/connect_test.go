package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
)

func TestConnectWithRetryRetriesUntilConnected(t *testing.T) {
	attempts := 0
	var logs []string
	connect := func(string, ...nats.Option) (*nats.Conn, error) {
		attempts++
		if attempts < 3 {
			return nil, nats.ErrNoServers
		}
		return &nats.Conn{}, nil
	}

	conn, err := connectWithRetry(
		context.Background(),
		"nats://nats.octoba.svc:4222",
		nil,
		time.Millisecond,
		func(format string, values ...any) {
			logs = append(logs, fmt.Sprintf(format, values...))
		},
		connect,
	)
	if err != nil {
		t.Fatalf("connectWithRetry() error = %v", err)
	}
	if conn == nil {
		t.Fatal("connectWithRetry() connection = nil")
	}
	if attempts != 3 {
		t.Errorf("connect attempts = %d, want 3", attempts)
	}
	if len(logs) != 2 {
		t.Fatalf("wait logs = %v, want one for each retry", logs)
	}
	for _, line := range logs {
		if !strings.Contains(line, "waiting for NATS") {
			t.Errorf("wait log %q does not say it is waiting for NATS", line)
		}
		if !strings.Contains(line, "nats://nats.octoba.svc:4222") {
			t.Errorf("wait log %q does not name the NATS URL", line)
		}
	}
}

func TestConnectWithRetryRedactsURLCredentials(t *testing.T) {
	attempts := 0
	var logs []string
	connect := func(url string, _ ...nats.Option) (*nats.Conn, error) {
		attempts++
		if attempts == 1 {
			return nil, fmt.Errorf("connect %q: %w", url, nats.ErrNoServers)
		}
		return &nats.Conn{}, nil
	}

	_, err := connectWithRetry(
		context.Background(),
		"nats://user:password@nats.octoba.svc:4222",
		nil,
		time.Millisecond,
		func(format string, values ...any) {
			logs = append(logs, fmt.Sprintf(format, values...))
		},
		connect,
	)
	if err != nil {
		t.Fatalf("connectWithRetry() error = %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("wait logs = %v, want one for the retry", logs)
	}
	if strings.Contains(logs[0], "user:password") {
		t.Errorf("wait log %q exposes URL credentials", logs[0])
	}
	if !strings.Contains(logs[0], "nats://nats.octoba.svc:4222") {
		t.Errorf("wait log %q does not name the redacted NATS URL", logs[0])
	}
}

func TestConnectJetStreamRedactsURLCredentialsInError(t *testing.T) {
	_, _, err := ConnectJetStream(
		Connection{URL: "nats://user:password@%", Secret: "nats"},
		&corev1.Secret{},
		"octoba-controller",
	)
	if err == nil {
		t.Fatal("ConnectJetStream() error = nil, want an invalid URL error")
	}
	if strings.Contains(err.Error(), "user:password") {
		t.Errorf("ConnectJetStream() error = %v, exposes URL credentials", err)
	}
	if !strings.Contains(err.Error(), `connect to NATS "***"`) {
		t.Errorf("ConnectJetStream() error = %v, want the redacted NATS URL", err)
	}
}

func TestRedactURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "without userinfo", raw: "nats://nats.octoba.svc:4222", want: "nats://nats.octoba.svc:4222"},
		{name: "user and password", raw: "nats://user:password@nats.octoba.svc:4222", want: "nats://nats.octoba.svc:4222"},
		{name: "token", raw: "nats://token@nats.octoba.svc:4222", want: "nats://nats.octoba.svc:4222"},
		{name: "invalid", raw: "nats://user:password@%", want: "***"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := redactURL(testCase.raw); got != testCase.want {
				t.Errorf("redactURL(%q) = %q, want %q", testCase.raw, got, testCase.want)
			}
		})
	}
}

func TestConnectWithRetryStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0

	_, err := connectWithRetry(
		ctx,
		"nats://127.0.0.1:4222",
		nil,
		time.Hour,
		func(string, ...any) {
			cancel()
		},
		func(string, ...nats.Option) (*nats.Conn, error) {
			attempts++
			return nil, nats.ErrNoServers
		},
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("connectWithRetry() error = %v, want context.Canceled", err)
	}
	if attempts != 1 {
		t.Errorf("connect attempts = %d, want 1 before the context ended", attempts)
	}
}

func TestConnectWithRetryReturnsPermanentError(t *testing.T) {
	_, invalidURLErr := url.Parse("://invalid")
	if invalidURLErr == nil {
		t.Fatal("url.Parse() error = nil, want an invalid URL error")
	}

	cases := []struct {
		name      string
		err       error
		wantError error
	}{
		{
			name:      "authentication",
			err:       fmt.Errorf("connect: %w", nats.ErrAuthorization),
			wantError: nats.ErrAuthorization,
		},
		{
			name:      "TLS handshake",
			err:       fmt.Errorf("connect: %w", fmt.Errorf("%w: %w", nats.ErrTLS, errors.New("certificate verify failed"))),
			wantError: nats.ErrTLS,
		},
		{
			name:      "TLS unavailable",
			err:       fmt.Errorf("connect: %w", nats.ErrSecureConnWanted),
			wantError: nats.ErrSecureConnWanted,
		},
		{
			name:      "invalid URL",
			err:       fmt.Errorf("connect: %w", invalidURLErr),
			wantError: invalidURLErr,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			attempts := 0
			logs := 0

			_, err := connectWithRetry(
				context.Background(),
				"nats://127.0.0.1:4222",
				nil,
				time.Millisecond,
				func(string, ...any) {
					logs++
				},
				func(string, ...nats.Option) (*nats.Conn, error) {
					attempts++
					return nil, testCase.err
				},
			)
			if !errors.Is(err, testCase.wantError) {
				t.Fatalf("connectWithRetry() error = %v, want %v", err, testCase.wantError)
			}
			if attempts != 1 {
				t.Errorf("connect attempts = %d, want no retry after a permanent failure", attempts)
			}
			if logs != 0 {
				t.Errorf("wait logs = %d, want none for a permanent failure", logs)
			}
		})
	}
}

func TestGatewayAndControllerReconnectWithoutLimit(t *testing.T) {
	cases := []struct {
		name       string
		clientName string
	}{
		{name: "gateway", clientName: "octoba-dispatcher"},
		{name: "controller", clientName: "octoba-controller"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := startReconnectNATSServer(t, -1)
			port := server.Addr().(*net.TCPAddr).Port
			conn, _, err := ConnectJetStreamWhenReady(
				context.Background(),
				Connection{URL: server.ClientURL(), Secret: "nats", Auth: AuthBasic},
				basicAuthSecret(),
				testCase.clientName,
				nil,
				fastReconnectOptions()...,
			)
			if err != nil {
				t.Fatalf("ConnectJetStreamWhenReady() error = %v", err)
			}
			t.Cleanup(conn.Close)

			server.Shutdown()
			waitForDisconnect(t, conn)

			// Give the client longer than the default limit of 60 attempts to
			// reconnect while NATS stays down.
			time.Sleep(time.Second)
			if conn.IsClosed() {
				t.Fatal("connection closed because NATS stayed down")
			}

			server = startReconnectNATSServer(t, port)
			t.Cleanup(server.Shutdown)
			waitForConnection(t, conn)
		})
	}
}

func startReconnectNATSServer(t *testing.T, port int) *natsserver.Server {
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
	return server
}

func fastReconnectOptions() []nats.Option {
	return []nats.Option{
		nats.ReconnectWait(time.Millisecond),
		nats.ReconnectJitter(time.Millisecond, time.Millisecond),
	}
}

func waitForDisconnect(t *testing.T, conn *nats.Conn) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for conn.IsConnected() {
		if time.Now().After(deadline) {
			t.Fatal("connection did not disconnect after NATS shut down")
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForConnection(t *testing.T, conn *nats.Conn) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for !conn.IsConnected() {
		if time.Now().After(deadline) {
			t.Fatal("connection did not reconnect after NATS returned")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestConnectRejectsNilSecret(t *testing.T) {
	connection := Connection{
		URL:    "nats://127.0.0.1:4222",
		Secret: "nats",
		Auth:   AuthBasic,
	}
	cases := []struct {
		name    string
		connect func() error
	}{
		{
			name: "Connect",
			connect: func() error {
				_, err := Connect(connection, nil)
				return err
			},
		},
		{
			name: "ConnectJetStream",
			connect: func() error {
				_, _, err := ConnectJetStream(connection, nil, "octoba-bootstrap")
				return err
			},
		},
		{
			name: "ConnectJetStreamWhenReady",
			connect: func() error {
				_, _, err := ConnectJetStreamWhenReady(context.Background(), connection, nil, "octoba-bootstrap", nil)
				return err
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.connect()
			if err == nil || !strings.Contains(err.Error(), "NATS Secret is nil") {
				t.Fatalf("%s() error = %v, want nil Secret error", testCase.name, err)
			}
		})
	}
}

func TestConnectJetStreamWhenReadyRejectsInvalidSecretWithoutRetrying(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	connection := Connection{
		URL:    "nats://127.0.0.1:4222",
		Secret: "nats",
		Auth:   AuthBasic,
		TLS:    true,
	}
	secret := &corev1.Secret{Data: map[string][]byte{
		"username": []byte("octoba"),
		"password": []byte("secret"),
		"ca.crt":   []byte("not a certificate"),
	}}

	started := time.Now()
	_, _, err := ConnectJetStreamWhenReady(ctx, connection, secret, "octoba-controller", nil)
	if err == nil || !strings.Contains(err.Error(), "ca.crt") {
		t.Fatalf("ConnectJetStreamWhenReady() error = %v, want the invalid Secret reason", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("ConnectJetStreamWhenReady() took %s, want an immediate error", elapsed)
	}
}

func TestConnectJetStreamWhenReadyRejectsMalformedCredentialWithoutRetrying(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	connection := Connection{
		URL:    "nats://127.0.0.1:4222",
		Secret: "nats",
		Auth:   AuthCredential,
	}
	secret := &corev1.Secret{Data: map[string][]byte{
		"creds": []byte("not a credential"),
	}}

	started := time.Now()
	_, _, err := ConnectJetStreamWhenReady(ctx, connection, secret, "octoba-gateway", nil)
	if err == nil || !strings.Contains(err.Error(), "creds") {
		t.Fatalf("ConnectJetStreamWhenReady() error = %v, want the invalid credential reason", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ConnectJetStreamWhenReady() error = %v, want no retry", err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Errorf("ConnectJetStreamWhenReady() took %s, want an immediate error", elapsed)
	}
}

func TestNATSOptionsRejectsUnsupportedAuth(t *testing.T) {
	_, err := natsOptions(
		Connection{Auth: AuthMethod("unknown")},
		&corev1.Secret{},
		"octoba-controller",
	)
	if err == nil || !strings.Contains(err.Error(), `unsupported`) || !strings.Contains(err.Error(), `"unknown"`) {
		t.Fatalf("natsOptions() error = %v, want unsupported auth method", err)
	}
}

func TestLogConnectionEventsLogsPermanentClose(t *testing.T) {
	server := startReconnectNATSServer(t, -1)
	port := server.Addr().(*net.TCPAddr).Port

	conn, _, err := ConnectJetStreamWhenReady(
		context.Background(),
		Connection{URL: server.ClientURL(), Secret: "nats", Auth: AuthBasic},
		basicAuthSecret(),
		"octoba-gateway",
		nil,
		fastReconnectOptions()...,
	)
	if err != nil {
		t.Fatalf("ConnectJetStreamWhenReady() error = %v", err)
	}
	t.Cleanup(conn.Close)

	logs := &bootstrapLogBuffer{}
	closed := make(chan error, 1)
	LogConnectionEvents(conn, logs.printf, nil, nil, func(err error) {
		closed <- err
	})

	server.Shutdown()
	startAuthNATSServer(t, port)

	select {
	case err := <-closed:
		if !strings.Contains(strings.ToLower(err.Error()), "authorization") {
			t.Errorf("closed reason = %v, want an authorization failure", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("connection did not close; connected = %t, last error = %v", conn.IsConnected(), conn.LastError())
	}

	if !strings.Contains(logs.String(), "NATS connection closed: ") {
		t.Errorf("close log does not name the reason:\n%s", logs.String())
	}
	if !strings.Contains(strings.ToLower(logs.String()), "authorization") {
		t.Errorf("close log does not name the authorization failure:\n%s", logs.String())
	}
}

func basicAuthSecret() *corev1.Secret {
	return &corev1.Secret{Data: map[string][]byte{
		"username": []byte("octoba"),
		"password": []byte("secret"),
	}}
}

func startAuthNATSServer(t *testing.T, port int) *natsserver.Server {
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

type bootstrapLogBuffer struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (b *bootstrapLogBuffer) printf(format string, values ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintf(&b.builder, format+"\n", values...)
}

func (b *bootstrapLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.String()
}
