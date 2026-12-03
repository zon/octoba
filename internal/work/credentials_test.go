package work

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestLoadCredentials(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{
		"username": "octoba",
		"password": "secret",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644); err != nil {
			t.Fatalf("write credential %q: %v", name, err)
		}
	}

	secret, err := LoadCredentials(dir, bootstrap.AuthBasic, false)
	if err != nil {
		t.Fatalf("LoadCredentials() error = %v", err)
	}
	if got := string(secret.Data["username"]); got != "octoba" {
		t.Errorf("username = %q", got)
	}
	if got := string(secret.Data["password"]); got != "secret" {
		t.Errorf("password = %q", got)
	}
}
