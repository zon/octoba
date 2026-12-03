package dispatcher

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	// CredentialDir is where the dispatcher Deployment mounts the NATS Secret.
	CredentialDir = "/etc/octoba/nats"
	// EnvNamespace names the namespace the dispatcher process runs in.
	EnvNamespace = "POD_NAMESPACE"
)

var namespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

// Settings is the bootstrap-rendered dispatcher environment.
type Settings struct {
	URL              string
	Auth             bootstrap.AuthMethod
	TLS              bool
	Stream           string
	PayloadLimit     int64
	DispatchAttempts int
	DispatchTimeout  time.Duration
	WorkflowTTL      time.Duration
	Namespace        string
}

// LoadSettings reads and validates the dispatcher environment.
func LoadSettings(getenv func(string) string) (Settings, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	url, err := requiredSetting(getenv, bootstrap.EnvNATSURL)
	if err != nil {
		return Settings{}, err
	}
	auth, err := authSetting(getenv)
	if err != nil {
		return Settings{}, err
	}
	tls, err := tlsSetting(getenv)
	if err != nil {
		return Settings{}, err
	}
	stream, err := requiredSetting(getenv, bootstrap.EnvNATSStream)
	if err != nil {
		return Settings{}, err
	}
	payload, err := payloadSetting(getenv)
	if err != nil {
		return Settings{}, err
	}
	attempts, err := attemptsSetting(getenv)
	if err != nil {
		return Settings{}, err
	}
	timeout, err := durationSetting(getenv, bootstrap.EnvDispatchTimeout)
	if err != nil {
		return Settings{}, err
	}
	ttl, err := durationSetting(getenv, bootstrap.EnvWorkflowTTL)
	if err != nil {
		return Settings{}, err
	}
	namespace, err := namespaceSetting(getenv)
	if err != nil {
		return Settings{}, err
	}

	return Settings{
		URL:              url,
		Auth:             auth,
		TLS:              tls,
		Stream:           stream,
		PayloadLimit:     payload,
		DispatchAttempts: attempts,
		DispatchTimeout:  timeout,
		WorkflowTTL:      ttl,
		Namespace:        namespace,
	}, nil
}

func requiredSetting(getenv func(string) string, name string) (string, error) {
	value := strings.TrimSpace(getenv(name))
	if value == "" {
		return "", fmt.Errorf("%s: required", name)
	}
	return value, nil
}

func authSetting(getenv func(string) string) (bootstrap.AuthMethod, error) {
	value, err := requiredSetting(getenv, bootstrap.EnvNATSAuth)
	if err != nil {
		return "", err
	}

	method := bootstrap.AuthMethod(value)
	switch method {
	case bootstrap.AuthBasic, bootstrap.AuthToken, bootstrap.AuthCredential, bootstrap.AuthNKey:
		return method, nil
	default:
		return "", fmt.Errorf("%s: invalid auth method %q", bootstrap.EnvNATSAuth, value)
	}
}

func tlsSetting(getenv func(string) string) (bool, error) {
	value, err := requiredSetting(getenv, bootstrap.EnvNATSTLS)
	if err != nil {
		return false, err
	}

	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s: invalid boolean %q", bootstrap.EnvNATSTLS, value)
	}
	return enabled, nil
}

func payloadSetting(getenv func(string) string) (int64, error) {
	value := strings.TrimSpace(getenv(bootstrap.EnvNATSMaxPayload))
	if value == "" {
		return 0, nil
	}

	payload, err := resource.ParseQuantity(value)
	if err != nil || payload.Sign() <= 0 {
		return 0, fmt.Errorf("%s: invalid quantity %q", bootstrap.EnvNATSMaxPayload, value)
	}
	return payload.Value(), nil
}

func attemptsSetting(getenv func(string) string) (int, error) {
	value, err := requiredSetting(getenv, bootstrap.EnvDispatchAttempts)
	if err != nil {
		return 0, err
	}

	attempts, err := strconv.Atoi(value)
	if err != nil || attempts < 1 {
		return 0, fmt.Errorf("%s: invalid count %q", bootstrap.EnvDispatchAttempts, value)
	}
	return attempts, nil
}

func durationSetting(getenv func(string) string, name string) (time.Duration, error) {
	value, err := requiredSetting(getenv, name)
	if err != nil {
		return 0, err
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s: invalid duration %q", name, value)
	}
	return duration, nil
}

func namespaceSetting(getenv func(string) string) (string, error) {
	if value := strings.TrimSpace(getenv(EnvNamespace)); value != "" {
		return value, nil
	}

	data, err := os.ReadFile(namespaceFile)
	if err != nil {
		return "", fmt.Errorf("%s: cannot determine namespace: %w", EnvNamespace, err)
	}
	namespace := strings.TrimSpace(string(data))
	if namespace == "" {
		return "", fmt.Errorf("%s: cannot determine namespace", EnvNamespace)
	}
	return namespace, nil
}
