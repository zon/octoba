package bootstrap

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestConnectionFromSecret(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]string
		auth    AuthMethod
		tls     bool
		wantErr []string
	}{
		{
			name: "basic",
			data: map[string]string{"username": "octoba", "password": "secret"},
			auth: AuthBasic,
		},
		{
			name: "token",
			data: map[string]string{"token": "secret"},
			auth: AuthToken,
		},
		{
			name: "credential",
			data: map[string]string{"creds": "secret"},
			auth: AuthCredential,
		},
		{
			name: "nkey",
			data: map[string]string{"nkey": "secret"},
			auth: AuthNKey,
		},
		{
			name: "basic with TLS",
			data: map[string]string{"username": "octoba", "password": "secret", "ca.crt": "ca"},
			auth: AuthBasic,
			tls:  true,
		},
		{
			name: "mutual TLS",
			data: map[string]string{
				"username": "octoba",
				"password": "secret",
				"ca.crt":   "ca",
				"tls.crt":  "cert",
				"tls.key":  "key",
			},
			auth: AuthBasic,
			tls:  true,
		},
		{
			name:    "multiple auth methods",
			data:    map[string]string{"username": "octoba", "password": "secret", "token": "secret"},
			wantErr: []string{"multiple auth methods", "basic", "token"},
		},
		{
			name:    "multiple key auth methods",
			data:    map[string]string{"creds": "creds", "nkey": "nkey"},
			wantErr: []string{"multiple auth methods", "credential", "nkey"},
		},
		{
			name:    "basic missing password",
			data:    map[string]string{"username": "octoba"},
			wantErr: []string{"basic", "password"},
		},
		{
			name:    "basic missing username",
			data:    map[string]string{"password": "secret"},
			wantErr: []string{"basic", "username"},
		},
		{
			name:    "empty basic value",
			data:    map[string]string{"username": "", "password": "secret"},
			wantErr: []string{"basic", "username"},
		},
		{
			name:    "empty token",
			data:    map[string]string{"token": ""},
			wantErr: []string{"token", "token"},
		},
		{
			name:    "empty credential",
			data:    map[string]string{"creds": ""},
			wantErr: []string{"credential", "creds"},
		},
		{
			name:    "empty nkey",
			data:    map[string]string{"nkey": ""},
			wantErr: []string{"nkey", "nkey"},
		},
		{
			name:    "no auth method",
			data:    map[string]string{"ca.crt": "ca"},
			wantErr: []string{"no auth method"},
		},
		{
			name:    "missing client key",
			data:    map[string]string{"username": "octoba", "password": "secret", "ca.crt": "ca", "tls.crt": "cert"},
			wantErr: []string{"tls.crt", "tls.key", "missing", "tls.key"},
		},
		{
			name:    "missing client certificate",
			data:    map[string]string{"username": "octoba", "password": "secret", "ca.crt": "ca", "tls.key": "key"},
			wantErr: []string{"tls.crt", "tls.key", "missing", "tls.crt"},
		},
		{
			name:    "empty client key",
			data:    map[string]string{"username": "octoba", "password": "secret", "ca.crt": "ca", "tls.crt": "cert", "tls.key": ""},
			wantErr: []string{"tls.crt", "tls.key", "missing", "tls.key"},
		},
		{
			name:    "empty CA",
			data:    map[string]string{"username": "octoba", "password": "secret", "ca.crt": ""},
			wantErr: []string{"ca.crt", "empty"},
		},
		{
			name:    "client pair without CA",
			data:    map[string]string{"username": "octoba", "password": "secret", "tls.crt": "cert", "tls.key": "key"},
			wantErr: []string{"tls.crt", "tls.key", "ca.crt"},
		},
		{
			name:    "client pair with empty CA",
			data:    map[string]string{"username": "octoba", "password": "secret", "ca.crt": "", "tls.crt": "cert", "tls.key": "key"},
			wantErr: []string{"ca.crt", "empty"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data:       secretData(tt.data),
			}

			got, err := ConnectionFromSecret(secret, "nats://nats.octoba.svc:4222")
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("ConnectionFromSecret() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("ConnectionFromSecret() error = %v", err)
			}
			if got.URL != "nats://nats.octoba.svc:4222" {
				t.Errorf("URL = %q, want %q", got.URL, "nats://nats.octoba.svc:4222")
			}
			if got.Secret != "nats" {
				t.Errorf("Secret = %q, want %q", got.Secret, "nats")
			}
			if got.Auth != tt.auth {
				t.Errorf("Auth = %q, want %q", got.Auth, tt.auth)
			}
			if got.TLS != tt.tls {
				t.Errorf("TLS = %v, want %v", got.TLS, tt.tls)
			}
		})
	}
}

func TestLoadConnection(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Data:       secretData(map[string]string{"token": "secret", "ca.crt": "ca"}),
	}

	tests := []struct {
		name     string
		secrets  *corev1.Secret
		secret   string
		wantErr  []string
		wantAuth AuthMethod
		wantTLS  bool
	}{
		{
			name:     "reads the referenced secret",
			secrets:  secret,
			secret:   "nats",
			wantAuth: AuthToken,
			wantTLS:  true,
		},
		{
			name:    "missing secret",
			secret:  "missing",
			wantErr: []string{"missing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var objects []runtime.Object
			if tt.secrets != nil {
				objects = append(objects, tt.secrets)
			}
			client := fake.NewSimpleClientset(objects...)

			got, err := LoadConnection(context.Background(), client.CoreV1().Secrets("octoba"), "nats://nats.octoba.svc:4222", tt.secret)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("LoadConnection() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConnection() error = %v", err)
			}
			if got.Secret != "nats" {
				t.Errorf("Secret = %q, want %q", got.Secret, "nats")
			}
			if got.Auth != tt.wantAuth {
				t.Errorf("Auth = %q, want %q", got.Auth, tt.wantAuth)
			}
			if got.TLS != tt.wantTLS {
				t.Errorf("TLS = %v, want %v", got.TLS, tt.wantTLS)
			}
		})
	}
}

func secretData(values map[string]string) map[string][]byte {
	data := make(map[string][]byte, len(values))
	for key, value := range values {
		data[key] = []byte(value)
	}
	return data
}
