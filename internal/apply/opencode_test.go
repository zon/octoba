package apply

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestOpenCodeProviders(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     []string
	}{
		{
			name: "root model is shared",
			contents: `
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
  orders.shipped:
    prompt: announce the shipment
`,
			want: []string{"anthropic"},
		},
		{
			name: "workflow models override the root model",
			contents: `
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
  orders.shipped:
    model: openai/gpt-5
    prompt: announce the shipment
`,
			want: []string{"anthropic", "openai"},
		},
		{
			name: "no model",
			contents: `
workflows:
  orders.created:
    command: [run]
`,
			want: nil,
		},
		{
			name: "repeats are removed",
			contents: `
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    model: anthropic/claude-haiku-5
    prompt: review the order
  orders.shipped:
    prompt: announce the shipment
`,
			want: []string{"anthropic"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
`+tt.contents)

			if got := OpenCodeProviders(cfg); !slices.Equal(got, tt.want) {
				t.Errorf("OpenCodeProviders() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResolveOpenCodeKeysFromOption(t *testing.T) {
	keys, err := ResolveOpenCodeKeys(
		[]string{"anthropic"},
		nil,
		map[string][]byte{"anthropic": []byte("new-key")},
	)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	if got := string(keys["anthropic"]); got != "new-key" {
		t.Errorf("key = %q, want new-key", got)
	}
}

func TestResolveOpenCodeKeysFromExistingSecret(t *testing.T) {
	secret := openCodeTestSecret("orders", map[string]string{"anthropic": "existing-key"})

	keys, err := ResolveOpenCodeKeys([]string{"anthropic"}, secret, nil)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	if got := string(keys["anthropic"]); got != "existing-key" {
		t.Errorf("key = %q, want existing-key", got)
	}
}

func TestResolveOpenCodeKeysForSeveralProviders(t *testing.T) {
	secret := openCodeTestSecret("orders", map[string]string{"anthropic": "existing-key"})

	keys, err := ResolveOpenCodeKeys(
		[]string{"anthropic", "openai"},
		secret,
		map[string][]byte{"openai": []byte("new-key")},
	)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	if got := string(keys["anthropic"]); got != "existing-key" {
		t.Errorf("anthropic key = %q, want existing-key", got)
	}
	if got := string(keys["openai"]); got != "new-key" {
		t.Errorf("openai key = %q, want new-key", got)
	}
}

func TestResolveOpenCodeKeysRequiresEveryProvider(t *testing.T) {
	secret := openCodeTestSecret("orders", map[string]string{"anthropic": "existing-key"})

	_, err := ResolveOpenCodeKeys(
		[]string{"anthropic", "openai"},
		secret,
		map[string][]byte{"anthropic": []byte("new-key")},
	)
	if err == nil {
		t.Fatal("ResolveOpenCodeKeys() error = nil, want a missing key error")
	}
	for _, part := range []string{"openai", "--model-api-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func TestResolveOpenCodeKeysRotatesExplicitKey(t *testing.T) {
	secret := openCodeTestSecret("orders", map[string]string{"anthropic": "existing-key"})

	keys, err := ResolveOpenCodeKeys(
		[]string{"anthropic"},
		secret,
		map[string][]byte{"anthropic": []byte("new-key")},
	)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	if got := string(keys["anthropic"]); got != "new-key" {
		t.Errorf("key = %q, want the rotated key", got)
	}
}

func TestRenderOpenCodeSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	identity := renderTestIdentity()

	secret, err := RenderOpenCodeSecret(
		cfg,
		identity,
		map[string][]byte{"anthropic": []byte("api-key")},
	)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}

	if got, want := secret.Name, RenderOpenCodeSecretName(identity.Identifier, cfg.Name); got != want {
		t.Errorf("Secret name = %q, want %q", got, want)
	}
	if got := secret.Namespace; got != cfg.Namespace {
		t.Errorf("Secret namespace = %q, want %q", got, cfg.Namespace)
	}
	if got := secret.Type; got != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want %q", got, corev1.SecretTypeOpaque)
	}
	if got := secret.Labels[ComponentLabel]; got != OpenCodeComponent {
		t.Errorf("component label = %q, want %q", got, OpenCodeComponent)
	}
	assertApplyIdentity(t, secret.Labels, secret.Annotations, cfg.Name)

	if len(secret.Data) != 1 {
		t.Errorf("Secret data keys = %v, want only %q", secret.Data, OpenCodeConfigKey)
	}
	keys := openCodeSecretKeys(t, secret)
	if got := keys["anthropic"]; got != "api-key" {
		t.Errorf("anthropic key = %q, want api-key", got)
	}
}

func TestRenderOpenCodeSecretName(t *testing.T) {
	identity := renderTestIdentity()
	if got, want := RenderOpenCodeSecretName(identity.Identifier, "orders"), "zon-orders-1a2b3c4d-orders-opencode"; got != want {
		t.Errorf("RenderOpenCodeSecretName() = %q, want %q", got, want)
	}

	identifier := strings.Repeat("a", maxNameLength)
	configName := strings.Repeat("b", maxNameLength)
	name := RenderOpenCodeSecretName(identifier, configName)
	if len(name) > maxNameLength {
		t.Errorf("name = %q, length %d, want at most %d", name, len(name), maxNameLength)
	}
	if name != RenderOpenCodeSecretName(identifier, configName) {
		t.Errorf("name = %q, want the same name on every render", name)
	}
}

func TestRenderOpenCodeSecretReusesExistingKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	existing := openCodeTestSecret(cfg.Namespace, map[string]string{"anthropic": "existing-key"})

	keys, err := ResolveOpenCodeKeys(OpenCodeProviders(cfg), existing, nil)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	secret, err := RenderOpenCodeSecret(cfg, renderTestIdentity(), keys)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}

	if got := openCodeSecretKeys(t, secret)["anthropic"]; got != "existing-key" {
		t.Errorf("anthropic key = %q, want existing-key", got)
	}
}

func TestRenderOpenCodeSecretRotatesExplicitKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	existing := openCodeTestSecret(cfg.Namespace, map[string]string{"anthropic": "existing-key"})

	keys, err := ResolveOpenCodeKeys(
		OpenCodeProviders(cfg),
		existing,
		map[string][]byte{"anthropic": []byte("rotated-key")},
	)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	secret, err := RenderOpenCodeSecret(cfg, renderTestIdentity(), keys)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}

	if got := openCodeSecretKeys(t, secret)["anthropic"]; got != "rotated-key" {
		t.Errorf("anthropic key = %q, want rotated-key", got)
	}
}

func TestRenderOpenCodeSecretRemovesUnusedProvider(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	existing := openCodeTestSecret(cfg.Namespace, map[string]string{
		"anthropic": "anthropic-key",
		"openai":    "openai-key",
	})

	keys, err := ResolveOpenCodeKeys(OpenCodeProviders(cfg), existing, nil)
	if err != nil {
		t.Fatalf("ResolveOpenCodeKeys() error = %v", err)
	}
	secret, err := RenderOpenCodeSecret(cfg, renderTestIdentity(), keys)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}

	rendered := openCodeSecretKeys(t, secret)
	if got := rendered["anthropic"]; got != "anthropic-key" {
		t.Errorf("anthropic key = %q, want anthropic-key", got)
	}
	if _, ok := rendered["openai"]; ok {
		t.Error("rendered OpenCode config kept the removed openai provider")
	}
}

func TestRenderOpenCodeSecretWithoutProviders(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
workflows:
  orders.created:
    command: [run]
`)

	secret, err := RenderOpenCodeSecret(cfg, renderTestIdentity(), nil)
	if err != nil {
		t.Fatalf("RenderOpenCodeSecret() error = %v", err)
	}
	if secret != nil {
		t.Errorf("RenderOpenCodeSecret() = %+v, want no Secret", secret)
	}
}

func openCodeSecretKeys(t *testing.T, secret *corev1.Secret) map[string]string {
	t.Helper()

	data, ok := secret.Data[OpenCodeConfigKey]
	if !ok {
		t.Fatalf("Secret data has no %q key: %v", OpenCodeConfigKey, secret.Data)
	}
	var rendered map[string]any
	if err := json.Unmarshal(data, &rendered); err != nil {
		t.Fatalf("parse %q: %v", OpenCodeConfigKey, err)
	}
	providers, ok := rendered["providers"].(map[string]any)
	if !ok {
		t.Fatalf("rendered config has no providers: %v", rendered)
	}

	keys := make(map[string]string, len(providers))
	for provider, value := range providers {
		entry, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("provider %q entry = %T, want an object", provider, value)
		}
		settings, ok := entry["settings"].(map[string]any)
		if !ok {
			t.Fatalf("provider %q has no settings: %v", provider, entry)
		}
		key, ok := settings["apiKey"].(string)
		if !ok {
			t.Fatalf("provider %q has no apiKey: %v", provider, settings)
		}
		keys[provider] = key
	}
	return keys
}

func TestApplyConfigSetRequiresOpenCodeKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:      set,
			Identity: renderTestIdentity(),
			Cluster:  renderTestClusterConfig(),
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)

	if err == nil {
		t.Fatal("ApplyConfigSet() error = nil, want a missing key error")
	}
	for _, part := range []string{"anthropic", "--model-api-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing key failure", store.calls)
	}
	if len(stream.calls) != 0 {
		t.Errorf("stream calls = %v, want none before the missing key failure", stream.calls)
	}
}

func TestApplyConfigSetAcceptsOpenCodeKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:          set,
			Identity:     renderTestIdentity(),
			Cluster:      renderTestClusterConfig(),
			ModelAPIKeys: map[string][]byte{"anthropic": []byte("new-key")},
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)
	if err != nil {
		t.Fatalf("ApplyConfigSet() error = %v", err)
	}
}

func TestApplyConfigSetAcceptsExistingOpenCodeKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	secret := openCodeTestSecret(cfg.Namespace, map[string]string{"anthropic": "existing-key"})
	secret.Name = RenderOpenCodeSecretName(renderTestIdentity().Identifier, cfg.Name)
	store.addSecret(secret)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:      set,
			Identity: renderTestIdentity(),
			Cluster:  renderTestClusterConfig(),
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)
	if err != nil {
		t.Fatalf("ApplyConfigSet() error = %v", err)
	}
}

func TestApplyConfigSetOpenCodeOptionServesSeveralConfigs(t *testing.T) {
	orders := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  orders.created:
    prompt: review the order
`)
	billing := renderTestConfig(t, "billing", `
namespace: billing
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
workflows:
  billing.created:
    prompt: review the bill
`)
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: orders.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(orders.Namespace)
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: billing.Namespace}})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(orders.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:          set,
			Identity:     renderTestIdentity(),
			Cluster:      renderTestClusterConfig(),
			ModelAPIKeys: map[string][]byte{"anthropic": []byte("new-key")},
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)
	if err != nil {
		t.Fatalf("ApplyConfigSet() error = %v", err)
	}
}

func openCodeTestSecret(namespace string, keys map[string]string) *corev1.Secret {
	providers := make(map[string]openCodeProvider, len(keys))
	for provider, key := range keys {
		providers[provider] = openCodeProvider{
			Settings: openCodeSettings{APIKey: key},
		}
	}
	data, _ := json.Marshal(openCodeConfig{Providers: providers})
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: namespace},
		Data:       map[string][]byte{OpenCodeConfigKey: data},
	}
}
