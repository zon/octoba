package work

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
)

func TestRuntimeDefaultsConnectTimeoutToOneMinute(t *testing.T) {
	if got := (Runtime{}).withDefaults().ConnectTimeout; got != time.Minute {
		t.Errorf("default connect timeout = %s, want 1 minute", got)
	}
}

func TestOpenClientWaitsForNATSUntilTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	started := time.Now()
	_, err = openClient(
		context.Background(),
		20*time.Millisecond,
		nil,
		Settings{URL: "nats://" + address},
		&corev1.Secret{},
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("openClient() error = %v, want context.DeadlineExceeded", err)
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	if !strings.Contains(err.Error(), "NATS") || !strings.Contains(err.Error(), "nats://"+address) {
		t.Errorf("error = %q, want it to name NATS and the server", err)
	}
	if elapsed := time.Since(started); elapsed < 20*time.Millisecond {
		t.Errorf("openClient() stopped after %s, want it to wait for NATS", elapsed)
	} else if elapsed > time.Second {
		t.Errorf("openClient() took %s, want it to stop at the timeout", elapsed)
	}
}
