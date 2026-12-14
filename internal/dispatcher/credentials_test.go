package dispatcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestLoadCredentials(t *testing.T) {
	tests := []struct {
		name string
		auth bootstrap.AuthMethod
		tls  bool
		data map[string]string
		want map[string]string
	}{
		{
			name: "basic",
			auth: bootstrap.AuthBasic,
			data: map[string]string{"username": "octoba", "password": "secret"},
			want: map[string]string{"username": "octoba", "password": "secret"},
		},
		{
			name: "token",
			auth: bootstrap.AuthToken,
			data: map[string]string{"token": "secret"},
			want: map[string]string{"token": "secret"},
		},
		{
			name: "credential",
			auth: bootstrap.AuthCredential,
			data: map[string]string{"creds": "secret"},
			want: map[string]string{"creds": "secret"},
		},
		{
			name: "nkey",
			auth: bootstrap.AuthNKey,
			data: map[string]string{"nkey": "secret"},
			want: map[string]string{"nkey": "secret"},
		},
		{
			name: "TLS CA",
			auth: bootstrap.AuthToken,
			tls:  true,
			data: map[string]string{"token": "secret", "ca.crt": "ca"},
			want: map[string]string{"token": "secret", "ca.crt": "ca"},
		},
		{
			name: "mutual TLS",
			auth: bootstrap.AuthToken,
			tls:  true,
			data: map[string]string{"token": "secret", "ca.crt": "ca", "tls.crt": "cert", "tls.key": "key"},
			want: map[string]string{"token": "secret", "ca.crt": "ca", "tls.crt": "cert", "tls.key": "key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeCredentials(t, tt.data)

			secret, err := LoadCredentials(dir, tt.auth, tt.tls)
			if err != nil {
				t.Fatalf("LoadCredentials() error = %v", err)
			}
			if len(secret.Data) != len(tt.want) {
				t.Errorf("Data has %d keys, want %d: %v", len(secret.Data), len(tt.want), secret.Data)
			}
			for key, want := range tt.want {
				if got := string(secret.Data[key]); got != want {
					t.Errorf("Data[%q] = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestLoadCredentialsErrors(t *testing.T) {
	tests := []struct {
		name string
		auth bootstrap.AuthMethod
		tls  bool
		data map[string]string
		want string
	}{
		{
			name: "missing auth file",
			auth: bootstrap.AuthBasic,
			data: map[string]string{"username": "octoba"},
			want: "password",
		},
		{
			name: "empty auth file",
			auth: bootstrap.AuthToken,
			data: map[string]string{"token": ""},
			want: "empty",
		},
		{
			name: "TLS needs a CA",
			auth: bootstrap.AuthToken,
			tls:  true,
			data: map[string]string{"token": "secret"},
			want: "ca.crt",
		},
		{
			name: "partial client certificate",
			auth: bootstrap.AuthToken,
			tls:  true,
			data: map[string]string{"token": "secret", "ca.crt": "ca", "tls.crt": "cert"},
			want: "tls.key",
		},
		{
			name: "multiple auth methods",
			auth: bootstrap.AuthToken,
			data: map[string]string{
				"token":    "secret",
				"username": "octoba",
				"password": "secret",
			},
			want: "multiple auth methods",
		},
		{
			name: "auth method does not match",
			auth: bootstrap.AuthToken,
			data: map[string]string{"username": "octoba", "password": "secret"},
			want: "does not match",
		},
		{
			name: "unknown auth",
			auth: "unknown",
			data: map[string]string{"token": "secret"},
			want: "unsupported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeCredentials(t, tt.data)

			_, err := LoadCredentials(dir, tt.auth, tt.tls)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("LoadCredentials() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func writeCredentials(t *testing.T, data map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for key, value := range data {
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0o600); err != nil {
			t.Fatalf("write %s: %v", key, err)
		}
	}
	return dir
}
