package work

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
)

func TestRuntimeDefaultsConnectTimeoutToOneMinute(t *testing.T) {
	if got := (Runtime{}).withDefaults().ConnectTimeout; got != time.Minute {
		t.Errorf("default connect timeout = %s, want 1 minute", got)
	}
}

func TestNATSJetStreamRejectsDisconnectedConnection(t *testing.T) {
	stream := natsJetStream{conn: &nats.Conn{}}

	_, err := stream.GetMsg("octoba", 42)
	if !errors.Is(err, nats.ErrDisconnected) {
		t.Errorf("GetMsg() error = %v, want a disconnected NATS failure", err)
	}
	if err == nil || !strings.Contains(err.Error(), "NATS") {
		t.Errorf("GetMsg() error = %v, want it to name NATS", err)
	}

	_, err = stream.StreamInfo("octoba")
	if !errors.Is(err, nats.ErrDisconnected) {
		t.Errorf("StreamInfo() error = %v, want a disconnected NATS failure", err)
	}

	_, err = stream.PublishMsg(&nats.Msg{Subject: "review.created"})
	if !errors.Is(err, nats.ErrDisconnected) {
		t.Errorf("PublishMsg() error = %v, want a disconnected NATS failure", err)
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
		Settings{URL: "nats://" + address, Auth: bootstrap.AuthBasic},
		&corev1.Secret{Data: map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		}},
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

func TestConnectStopsWhenContextEnds(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = Connect(ctx, Settings{URL: "nats://" + address, Auth: bootstrap.AuthBasic}, &corev1.Secret{
		Data: map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connect() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Connect() took %s, want it to stop when the context ends", elapsed)
	}
}
