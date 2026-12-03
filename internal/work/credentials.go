package work

import (
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/dispatcher"
	corev1 "k8s.io/api/core/v1"
)

// LoadCredentials reads the mounted NATS Secret files for the auth method.
func LoadCredentials(dir string, auth bootstrap.AuthMethod, tlsEnabled bool) (*corev1.Secret, error) {
	return dispatcher.LoadCredentials(dir, auth, tlsEnabled)
}
