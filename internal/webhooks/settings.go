package webhooks

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/zon/octoba/internal/bootstrap"
	"k8s.io/apimachinery/pkg/api/resource"
)

// Settings is the bootstrap-rendered NATS environment for the webhook gateway.
type Settings struct {
	URL          string
	Auth         bootstrap.AuthMethod
	TLS          bool
	Stream       string
	PayloadLimit int64
}

// LoadSettings reads and validates the webhook gateway NATS environment.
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

	return Settings{
		URL:          url,
		Auth:         auth,
		TLS:          tls,
		Stream:       stream,
		PayloadLimit: payload,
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
