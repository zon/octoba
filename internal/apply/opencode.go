package apply

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// OpenCodeConfigKey holds the rendered OpenCode config in its Secret.
	OpenCodeConfigKey = "opencode.json"
	// OpenCodeComponent marks the OpenCode Secret.
	OpenCodeComponent = "opencode"

	openCodePurpose = "opencode"
)

type openCodeConfig struct {
	Providers map[string]openCodeProvider `json:"providers"`
}

type openCodeProvider struct {
	Settings openCodeSettings `json:"settings"`
}

type openCodeSettings struct {
	APIKey string `json:"apiKey"`
}

// OpenCodeProviders returns the sorted, distinct providers of every effective
// model in a config file.
func OpenCodeProviders(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}

	seen := make(map[string]struct{})
	workflows := append(sortedWorkflows(cfg), sortedScheduleWorkflows(cfg)...)
	for _, workflow := range workflows {
		provider, _, _ := strings.Cut(workflow.EffectiveModel, "/")
		if provider != "" {
			seen[provider] = struct{}{}
		}
	}

	providers := make([]string, 0, len(seen))
	for provider := range seen {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	return providers
}

// ResolveOpenCodeKeys returns the API key for each provider. An explicit option
// replaces the key in the existing Secret.
func ResolveOpenCodeKeys(
	providers []string,
	existing *corev1.Secret,
	options map[string][]byte,
) (map[string][]byte, error) {
	existingKeys, err := openCodeKeysFromSecret(existing)
	if err != nil {
		return nil, err
	}

	keys := make(map[string][]byte, len(providers))
	for _, provider := range providers {
		if key, ok := options[provider]; ok {
			if len(key) == 0 {
				return nil, fmt.Errorf(
					"apply: --model-api-key %s: API key file is empty",
					provider,
				)
			}
			keys[provider] = append([]byte(nil), key...)
			continue
		}
		if key := existingKeys[provider]; len(key) > 0 {
			keys[provider] = key
			continue
		}
		return nil, fmt.Errorf(
			"apply: provider %q has no API key; pass --model-api-key %s=<path> or add it to the OpenCode Secret",
			provider,
			provider,
		)
	}
	return keys, nil
}

func openCodeKeysFromSecret(secret *corev1.Secret) (map[string][]byte, error) {
	keys := make(map[string][]byte)
	if secret == nil {
		return keys, nil
	}

	data := secret.Data[OpenCodeConfigKey]
	if len(data) == 0 {
		return keys, nil
	}

	var rendered openCodeConfig
	if err := json.Unmarshal(data, &rendered); err != nil {
		return nil, fmt.Errorf(
			"apply: Secret %q in namespace %q: parse %q: %w",
			secret.Name,
			secret.Namespace,
			OpenCodeConfigKey,
			err,
		)
	}
	for provider, entry := range rendered.Providers {
		if entry.Settings.APIKey != "" {
			keys[provider] = []byte(entry.Settings.APIKey)
		}
	}
	return keys, nil
}

// RenderOpenCodeSecretName is the deterministic OpenCode Secret name for a
// config file.
func RenderOpenCodeSecretName(identifier, configName string) string {
	return repositoryResourceName(identifier, configName, openCodePurpose)
}

// RenderOpenCodeSecret renders the OpenCode config for the given provider keys.
// It returns no Secret when there are no keys.
func RenderOpenCodeSecret(
	cfg *config.Config,
	identity repository.Identity,
	keys map[string][]byte,
) (*corev1.Secret, error) {
	if cfg == nil {
		return nil, fmt.Errorf("render OpenCode Secret: config is nil")
	}
	if len(keys) == 0 {
		return nil, nil
	}

	providers := make(map[string]openCodeProvider, len(keys))
	for provider, key := range keys {
		providers[provider] = openCodeProvider{
			Settings: openCodeSettings{APIKey: string(key)},
		}
	}
	data, err := json.Marshal(openCodeConfig{Providers: providers})
	if err != nil {
		return nil, fmt.Errorf("render OpenCode Secret: marshal %q: %w", OpenCodeConfigKey, err)
	}

	labels := ResourceLabels(identity, cfg.Name)
	labels[ComponentLabel] = OpenCodeComponent
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RenderOpenCodeSecretName(identity.Identifier, cfg.Name),
			Namespace:   cfg.Namespace,
			Labels:      labels,
			Annotations: ResourceAnnotations(identity),
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{OpenCodeConfigKey: data},
	}, nil
}

func resolveOpenCodeKeys(
	rendered []*ConfigResources,
	identity repository.Identity,
	existing ExistingResources,
	options map[string][]byte,
) error {
	for _, item := range rendered {
		providers := OpenCodeProviders(item.Config)
		if len(providers) == 0 {
			continue
		}

		name := RenderOpenCodeSecretName(identity.Identifier, item.Config.Name)
		secret := existingSecret(existing, item.Config.Namespace, name)
		keys, err := ResolveOpenCodeKeys(providers, secret, options)
		if err != nil {
			return fmt.Errorf("%s: %w", item.Config.File, err)
		}
		renderedSecret, err := RenderOpenCodeSecret(item.Config, identity, keys)
		if err != nil {
			return fmt.Errorf("%s: %w", item.Config.File, err)
		}
		item.OpenCodeKeys = keys
		item.OpenCodeSecret = renderedSecret
	}
	return nil
}

func existingSecret(existing ExistingResources, namespace, name string) *corev1.Secret {
	for _, secret := range existing.Secrets {
		if secret != nil && secret.Namespace == namespace && secret.Name == name {
			return secret
		}
	}
	return nil
}
