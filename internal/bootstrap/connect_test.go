package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
			return nil, fmt.Errorf("connect: %w", nats.ErrAuthorization)
		},
	)
	if !errors.Is(err, nats.ErrAuthorization) {
		t.Fatalf("connectWithRetry() error = %v, want nats.ErrAuthorization", err)
	}
	if attempts != 1 {
		t.Errorf("connect attempts = %d, want no retry after an authentication failure", attempts)
	}
	if logs != 0 {
		t.Errorf("wait logs = %d, want none for a permanent failure", logs)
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
