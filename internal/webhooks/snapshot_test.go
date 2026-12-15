package webhooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSnapshotLoadsRepoSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "webhooks.yaml")
	secretsDir := filepath.Join(dir, "repos")

	config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: shared
  - uri: github.com/zon/other
    secret: shared
  - uri: github.com/zon/third
    secret: other
`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	writeSecretFile(t, secretsDir, "shared", "shared-secret")
	writeSecretFile(t, secretsDir, "other", "other-secret")

	snapshot, err := LoadSnapshot(configPath, secretsDir)
	if err != nil {
		t.Fatalf("LoadSnapshot() error = %v", err)
	}
	if snapshot.Config == nil {
		t.Fatal("Snapshot.Config = nil, want the loaded config")
	}
	want := map[string]string{
		"shared": "shared-secret",
		"other":  "other-secret",
	}
	if len(snapshot.Secrets) != len(want) {
		t.Fatalf("Secrets = %#v, want %#v", snapshot.Secrets, want)
	}
	for name, value := range want {
		if snapshot.Secrets[name] != value {
			t.Errorf("Secrets[%q] = %q, want %q", name, snapshot.Secrets[name], value)
		}
	}
}

func TestLoadSnapshotRejectsMissingRepoSecret(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "webhooks.yaml")

	config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: missing
`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := LoadSnapshot(configPath, filepath.Join(dir, "repos"))
	if err == nil {
		t.Fatal("LoadSnapshot() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Errorf("error %q does not name the secret", err)
	}
}

func TestLoadSnapshotRejectsEmptyRepoSecret(t *testing.T) {
	for name, value := range map[string]string{
		"empty":      "",
		"whitespace": " \n\t",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "webhooks.yaml")
			secretsDir := filepath.Join(dir, "repos")

			config := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: empty
`
			if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			writeSecretFile(t, secretsDir, "empty", value)

			_, err := LoadSnapshot(configPath, secretsDir)
			if err == nil {
				t.Fatal("LoadSnapshot() error = nil, want an error")
			}
			if !strings.Contains(err.Error(), "empty") {
				t.Errorf("error %q does not name the secret", err)
			}
		})
	}
}

func writeSecretFile(t *testing.T, dir, name, value string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("create secret directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "secret"), []byte(value), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
}
