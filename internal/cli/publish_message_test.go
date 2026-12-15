package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/publish"
)

func TestPublishMessageReadsPayloadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payload")
	if err := os.WriteFile(path, []byte(`{"order":123}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	t.Setenv(publish.PayloadFileEnv, path)

	original := runPublishMessage
	t.Cleanup(func() { runPublishMessage = original })
	var gotSubject string
	var gotData []byte
	runPublishMessage = func(_ context.Context, subject string, data []byte, _ publish.MessageRuntime) error {
		gotSubject = subject
		gotData = data
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish-message", "orders.created"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	if gotSubject != "orders.created" || string(gotData) != `{"order":123}` {
		t.Errorf("publish-message subject = %q, data = %q", gotSubject, gotData)
	}
}

func TestPublishMessageRequiresPayloadFileEnv(t *testing.T) {
	t.Setenv(publish.PayloadFileEnv, "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish-message", "orders.created"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), publish.PayloadFileEnv) {
		t.Errorf("stderr = %q, want it to name %s", stderr.String(), publish.PayloadFileEnv)
	}
}

func TestPublishMessageReadFailureExitsOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	t.Setenv(publish.PayloadFileEnv, path)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"publish-message", "orders.created"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run() = %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), path) {
		t.Errorf("stderr = %q, want it to name %s", stderr.String(), path)
	}
}
