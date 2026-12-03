package dispatcher

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var credentialFiles = map[bootstrap.AuthMethod][]string{
	bootstrap.AuthBasic:      {"username", "password"},
	bootstrap.AuthToken:      {"token"},
	bootstrap.AuthCredential: {"creds"},
	bootstrap.AuthNKey:       {"nkey"},
}

// LoadCredentials reads the mounted NATS Secret files for the auth method.
func LoadCredentials(dir string, auth bootstrap.AuthMethod, tlsEnabled bool) (*corev1.Secret, error) {
	keys, ok := credentialFiles[auth]
	if !ok {
		return nil, fmt.Errorf("NATS auth method %q: unsupported", auth)
	}

	data := make(map[string][]byte, len(keys)+3)
	for _, key := range keys {
		value, err := readCredentialFile(dir, key, true)
		if err != nil {
			return nil, err
		}
		data[key] = value
	}

	if tlsEnabled {
		ca, err := readCredentialFile(dir, "ca.crt", true)
		if err != nil {
			return nil, err
		}
		data["ca.crt"] = ca

		cert, certErr := readCredentialFile(dir, "tls.crt", false)
		key, keyErr := readCredentialFile(dir, "tls.key", false)
		if certErr != nil {
			return nil, certErr
		}
		if keyErr != nil {
			return nil, keyErr
		}
		if (cert == nil) != (key == nil) {
			return nil, fmt.Errorf("tls.crt and tls.key must be provided together")
		}
		if cert != nil {
			data["tls.crt"] = cert
			data["tls.key"] = key
		}
	}

	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats"},
		Data:       data,
	}, nil
}

func readCredentialFile(dir, key string, required bool) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, key))
	if err != nil {
		if !required && os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("NATS credential %q: %w", filepath.Join(dir, key), err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("NATS credential %q: empty", filepath.Join(dir, key))
	}
	return data, nil
}
