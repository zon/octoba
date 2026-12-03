package webhooks

import (
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestLoadSettings(t *testing.T) {
	values := map[string]string{
		bootstrap.EnvNATSURL:        "nats://nats.octoba.svc:4222",
		bootstrap.EnvNATSAuth:       "token",
		bootstrap.EnvNATSTLS:        "true",
		bootstrap.EnvNATSStream:     "orders",
		bootstrap.EnvNATSMaxPayload: "1Mi",
	}

	settings, err := LoadSettings(mapEnv(values))
	if err != nil {
		t.Fatalf("LoadSettings() error = %v", err)
	}

	if settings.URL != values[bootstrap.EnvNATSURL] {
		t.Errorf("URL = %q, want %q", settings.URL, values[bootstrap.EnvNATSURL])
	}
	if settings.Auth != bootstrap.AuthToken {
		t.Errorf("Auth = %q, want %q", settings.Auth, bootstrap.AuthToken)
	}
	if !settings.TLS {
		t.Error("TLS = false, want true")
	}
	if settings.Stream != values[bootstrap.EnvNATSStream] {
		t.Errorf("Stream = %q, want %q", settings.Stream, values[bootstrap.EnvNATSStream])
	}
	if settings.PayloadLimit != 1<<20 {
		t.Errorf("PayloadLimit = %d, want 1Mi", settings.PayloadLimit)
	}
}

func TestLoadSettingsWithoutPayloadLimit(t *testing.T) {
	values := map[string]string{
		bootstrap.EnvNATSURL:    "nats://nats.octoba.svc:4222",
		bootstrap.EnvNATSAuth:   "basic",
		bootstrap.EnvNATSTLS:    "false",
		bootstrap.EnvNATSStream: "octoba",
	}

	settings, err := LoadSettings(mapEnv(values))
	if err != nil {
		t.Fatalf("LoadSettings() error = %v", err)
	}
	if settings.PayloadLimit != 0 {
		t.Errorf("PayloadLimit = %d, want 0", settings.PayloadLimit)
	}
}

func TestLoadSettingsErrors(t *testing.T) {
	valid := map[string]string{
		bootstrap.EnvNATSURL:        "nats://nats.octoba.svc:4222",
		bootstrap.EnvNATSAuth:       "basic",
		bootstrap.EnvNATSTLS:        "false",
		bootstrap.EnvNATSStream:     "octoba",
		bootstrap.EnvNATSMaxPayload: "1Mi",
	}

	tests := []struct {
		name   string
		mutate func(map[string]string)
		want   string
	}{
		{
			name:   "missing URL",
			mutate: func(values map[string]string) { delete(values, bootstrap.EnvNATSURL) },
			want:   bootstrap.EnvNATSURL,
		},
		{
			name:   "missing auth",
			mutate: func(values map[string]string) { delete(values, bootstrap.EnvNATSAuth) },
			want:   bootstrap.EnvNATSAuth,
		},
		{
			name:   "invalid auth",
			mutate: func(values map[string]string) { values[bootstrap.EnvNATSAuth] = "unknown" },
			want:   bootstrap.EnvNATSAuth,
		},
		{
			name:   "missing TLS",
			mutate: func(values map[string]string) { delete(values, bootstrap.EnvNATSTLS) },
			want:   bootstrap.EnvNATSTLS,
		},
		{
			name:   "invalid TLS",
			mutate: func(values map[string]string) { values[bootstrap.EnvNATSTLS] = "sometimes" },
			want:   bootstrap.EnvNATSTLS,
		},
		{
			name:   "missing stream",
			mutate: func(values map[string]string) { delete(values, bootstrap.EnvNATSStream) },
			want:   bootstrap.EnvNATSStream,
		},
		{
			name:   "invalid payload",
			mutate: func(values map[string]string) { values[bootstrap.EnvNATSMaxPayload] = "large" },
			want:   bootstrap.EnvNATSMaxPayload,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values := make(map[string]string, len(valid))
			for key, value := range valid {
				values[key] = value
			}
			tt.mutate(values)

			_, err := LoadSettings(mapEnv(values))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("LoadSettings() error = %v, want it to name %q", err, tt.want)
			}
		})
	}
}

func mapEnv(values map[string]string) func(string) string {
	return func(name string) string {
		return values[name]
	}
}
