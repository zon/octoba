package bootstrap

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AuthMethod is the NATS authentication method recorded in the cluster config.
type AuthMethod string

const (
	AuthBasic      AuthMethod = "basic"
	AuthToken      AuthMethod = "token"
	AuthCredential AuthMethod = "credential"
	AuthNKey       AuthMethod = "nkey"
)

// Connection holds the NATS settings derived from the referenced Secret.
type Connection struct {
	URL    string
	Secret string
	Auth   AuthMethod
	TLS    bool
}

// SecretGetter reads a Kubernetes Secret.
type SecretGetter interface {
	Get(ctx context.Context, name string, opts metav1.GetOptions) (*corev1.Secret, error)
}

// LoadConnection reads the named Secret and derives the NATS connection from it.
func LoadConnection(ctx context.Context, secrets SecretGetter, url, name string) (Connection, error) {
	connection, _, err := Load(ctx, secrets, url, name)
	return connection, err
}

// Load reads the named Secret and derives the NATS connection from it.
func Load(ctx context.Context, secrets SecretGetter, url, name string) (Connection, *corev1.Secret, error) {
	secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Connection{}, nil, fmt.Errorf("NATS Secret %q: %w", name, err)
	}

	connection, err := ConnectionFromSecret(secret, url)
	if err != nil {
		return Connection{}, nil, fmt.Errorf("NATS Secret %q: %w", name, err)
	}
	connection.Secret = name
	return connection, secret, nil
}

// ConnectionFromSecret derives the NATS connection from a Secret.
func ConnectionFromSecret(secret *corev1.Secret, url string) (Connection, error) {
	auth, tls, err := credentials(secret)
	if err != nil {
		return Connection{}, err
	}

	return Connection{
		URL:    url,
		Secret: secret.Name,
		Auth:   auth,
		TLS:    tls,
	}, nil
}

type authKeys struct {
	method AuthMethod
	keys   []string
}

var authMethods = []authKeys{
	{method: AuthBasic, keys: []string{"username", "password"}},
	{method: AuthToken, keys: []string{"token"}},
	{method: AuthCredential, keys: []string{"creds"}},
	{method: AuthNKey, keys: []string{"nkey"}},
}

func credentials(secret *corev1.Secret) (AuthMethod, bool, error) {
	methods := presentAuthMethods(secret.Data)
	if len(methods) == 0 {
		return "", false, fmt.Errorf("no auth method: expected username/password, token, creds, or nkey")
	}
	if len(methods) > 1 {
		return "", false, fmt.Errorf("multiple auth methods: %s", describeAuthMethods(methods))
	}

	method := methods[0]
	if err := requireKeys(secret.Data, method); err != nil {
		return "", false, err
	}
	if err := requireTLSPair(secret.Data); err != nil {
		return "", false, err
	}

	return method, hasValue(secret.Data, "ca.crt"), nil
}

func presentAuthMethods(data map[string][]byte) []AuthMethod {
	var methods []AuthMethod
	for _, auth := range authMethods {
		for _, key := range auth.keys {
			if _, ok := data[key]; ok {
				methods = append(methods, auth.method)
				break
			}
		}
	}
	return methods
}

func requireKeys(data map[string][]byte, method AuthMethod) error {
	for _, key := range keysFor(method) {
		if !hasValue(data, key) {
			return fmt.Errorf("%s auth requires key %q", method, key)
		}
	}
	return nil
}

func requireTLSPair(data map[string][]byte) error {
	if _, hasCA := data["ca.crt"]; hasCA && !hasValue(data, "ca.crt") {
		return fmt.Errorf("ca.crt must not be empty")
	}

	cert, hasCert := data["tls.crt"]
	key, hasKey := data["tls.key"]
	if hasCert != hasKey {
		missing := "tls.key"
		if !hasCert {
			missing = "tls.crt"
		}
		return fmt.Errorf("tls.crt and tls.key must be provided together: missing %q", missing)
	}
	if !hasCert {
		return nil
	}

	if len(cert) == 0 {
		return fmt.Errorf("tls.crt and tls.key must be provided together: missing %q", "tls.crt")
	}
	if len(key) == 0 {
		return fmt.Errorf("tls.crt and tls.key must be provided together: missing %q", "tls.key")
	}
	if !hasValue(data, "ca.crt") {
		return fmt.Errorf("tls.crt and tls.key require a non-empty ca.crt")
	}
	return nil
}

func keysFor(method AuthMethod) []string {
	for _, auth := range authMethods {
		if auth.method == method {
			return auth.keys
		}
	}
	return nil
}

func describeAuthMethods(methods []AuthMethod) string {
	descriptions := make([]string, 0, len(methods))
	for _, method := range methods {
		descriptions = append(descriptions, fmt.Sprintf("%s (%s)", method, strings.Join(keysFor(method), ", ")))
	}
	return strings.Join(descriptions, ", ")
}

func hasValue(data map[string][]byte, key string) bool {
	return len(data[key]) > 0
}
