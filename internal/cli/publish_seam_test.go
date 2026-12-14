//go:build seam

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/publish"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

func TestPublishCommandPassesArguments(t *testing.T) {
	originalRun := runPublish
	originalClients := publishClients
	t.Cleanup(func() {
		runPublish = originalRun
		publishClients = originalClients
	})

	publishClients = func(string) (kubernetes.Interface, dynamic.Interface, error) {
		return nil, nil, nil
	}
	var gotArgs publish.Args
	runPublish = func(_ context.Context, args publish.Args, _ publish.Runtime) error {
		gotArgs = args
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish", "orders.created", "message.json", "--namespace", "orders"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := publish.Args{Namespace: "orders", Subject: "orders.created", File: "message.json"}
	if gotArgs != want {
		t.Errorf("Args = %+v, want %+v", gotArgs, want)
	}
}

func TestPublishCommandFailureExitsOne(t *testing.T) {
	originalRun := runPublish
	originalClients := publishClients
	t.Cleanup(func() {
		runPublish = originalRun
		publishClients = originalClients
	})
	publishClients = func(string) (kubernetes.Interface, dynamic.Interface, error) {
		return nil, nil, nil
	}
	runPublish = func(context.Context, publish.Args, publish.Runtime) error {
		return &testPublishError{}
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish", "orders.created", "--namespace", "orders"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "publish failed") {
		t.Errorf("stderr = %q, want the publish error", stderr.String())
	}
}

func TestPublishCommandRequiresNamespace(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish", "orders.created"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--namespace") {
		t.Errorf("stderr = %q, want it to name --namespace", stderr.String())
	}
}

type testPublishError struct{}

func (*testPublishError) Error() string { return "publish failed" }
