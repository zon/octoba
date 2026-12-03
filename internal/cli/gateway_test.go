package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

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
