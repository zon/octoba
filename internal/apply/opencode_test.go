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
