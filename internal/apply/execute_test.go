package apply

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPlanExecutorRunsOperationsInOrder(t *testing.T) {
	store := newMemoryResourceStore()
	plan := &Plan{Operations: []Operation{
		{Action: ActionCreate, Resource: testConfigMap("orders", "first")},
		{Action: ActionUpdate, Resource: testConfigMap("orders", "second")},
		{Action: ActionDelete, Resource: testConfigMap("orders", "third")},
	}}

	err := (&PlanExecutor{Resources: store}).Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	want := []string{"create/ConfigMap/first", "update/ConfigMap/second", "delete/ConfigMap/third"}
	if !reflect.DeepEqual(store.calls, want) {
		t.Errorf("calls = %v, want %v", store.calls, want)
	}
}

func TestPlanExecutorStopsBeforeResourcesWhenStreamFails(t *testing.T) {
	store := newMemoryResourceStore()
	leases := fake.NewSimpleClientset().CoordinationV1().Leases("octoba")
	stream := &fakeStreamClient{
		config:    nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.existing"}},
		updateErr: errors.New("subjects overlap with an existing stream"),
	}
	plan := &Plan{Operations: []Operation{
		{Action: ActionAddStreamSubjects, Resource: Resource{Kind: StreamKind}, Subjects: []string{"orders.failed"}},
		{Action: ActionCreate, Resource: testConfigMap("orders", "first")},
	}}
	executor := &PlanExecutor{
		Resources:       store,
		Stream:          stream,
		Leases:          leases,
		StreamNamespace: "octoba",
		StreamName:      "octoba",
		LeaseOptions:    StreamLeaseOptions{Holder: "test", Wait: 1},
	}

	err := executor.Execute(context.Background(), plan)

	if err == nil || !strings.Contains(err.Error(), "orders.failed") {
		t.Fatalf("Execute() error = %v, want the stream rejection", err)
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none after a stream failure", store.calls)
	}
}

func TestApplyConfigSetLeavesResourcesUnchangedWhenStreamFails(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{
		config:    nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.existing"}},
		updateErr: errors.New("subjects overlap with an existing stream"),
	}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:      set,
			Identity: renderTestIdentity(),
			Cluster:  renderTestClusterConfig(),
			Secret:   &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: cfg.OctobaNamespace}},
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)

	if err == nil || !strings.Contains(err.Error(), "orders.created") {
		t.Fatalf("ApplyConfigSet() error = %v, want the stream rejection", err)
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none after a stream failure", store.calls)
	}
}

func TestApplyConfigSetRequiresNATSSecretInEveryRepoNamespace(t *testing.T) {
	orders := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
`)
	billing := renderTestConfig(t, "billing", `
namespace: billing
image:
  repository: ghcr.io/zon/work
triggers:
  billing.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: orders.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(orders.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(orders.OctobaNamespace)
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing Secret error")
	}
	for _, part := range []string{"billing", NATSSecretName} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing Secret failure", store.calls)
	}
}

func TestApplyConfigSetAcceptsMountedSecrets(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
secrets:
  - name: shared
    destDir: /run/shared
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destFile: /run/secrets/token.txt
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: cfg.Namespace},
		Data:       map[string][]byte{"config": []byte("value")},
	})
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-token", Namespace: cfg.Namespace},
		Data:       map[string][]byte{"token.txt": []byte("value")},
	})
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
	if len(store.calls) == 0 {
		t.Error("ApplyConfigSet() made no resource calls")
	}
}

func TestApplyConfigSetRequiresMountedSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
secrets:
  - name: shared
    destDir: /run/shared
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("key"),
		},
		ApplyRuntime{
			Resources:    store,
			Stream:       stream,
			Leases:       leases,
			LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
		},
	)

	if err == nil {
		t.Fatal("ApplyConfigSet() error = nil, want a missing mounted Secret error")
	}
	workflow := cfg.Triggers["orders.created"]
	for _, part := range []string{cfg.File, workflow.Name, "shared"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing mounted Secret failure", store.calls)
	}
	if len(stream.calls) != 0 {
		t.Errorf("stream calls = %v, want none before the missing mounted Secret failure", stream.calls)
	}
}

func TestApplyConfigSetRequiresMountedSecretKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destFile: /run/secrets/token.txt
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-token", Namespace: cfg.Namespace},
		Data:       map[string][]byte{"other": []byte("value")},
	})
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing mounted key error")
	}
	workflow := cfg.Triggers["orders.created"]
	for _, part := range []string{cfg.File, workflow.Name, "orders-token", "token.txt"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing mounted key failure", store.calls)
	}
	if len(stream.calls) != 0 {
		t.Errorf("stream calls = %v, want none before the missing mounted key failure", stream.calls)
	}
}

func TestApplyConfigSetRequiresGitSecretInEveryRepoNamespace(t *testing.T) {
	orders := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	billing := renderTestConfig(t, "billing", `
namespace: billing
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  billing.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: orders.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(orders.Namespace)
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: billing.Namespace}})
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: orders.Namespace},
		Data:       map[string][]byte{GitPrivateKey: []byte("key")},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(orders.OctobaNamespace)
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing git Secret error")
	}
	for _, part := range []string{billing.Namespace, GitSecretName, "--git-private-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing git Secret failure", store.calls)
	}
}

func TestApplyConfigSetRequiresGitPrivateKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace}})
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing ssh-privatekey error")
	}
	for _, part := range []string{cfg.Namespace, GitSecretName, GitPrivateKey, "--git-private-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing ssh-privatekey failure", store.calls)
	}
}

func TestApplyConfigSetAcceptsExistingGitCredentials(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Data:       map[string][]byte{GitPrivateKey: []byte("key")},
	})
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
	if len(store.calls) == 0 {
		t.Error("ApplyConfigSet() made no resource calls")
	}
}

func TestApplyConfigSetCreatesGitSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("private-key"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeSSHAuth {
		t.Errorf("Secret type = %q, want %q", secret.Type, corev1.SecretTypeSSHAuth)
	}
	if got := string(secret.Data[GitPrivateKey]); got != "private-key" {
		t.Errorf("Secret %q = %q, want private-key", GitPrivateKey, got)
	}
	if _, ok := secret.Data[GitKnownHosts]; ok {
		t.Errorf("Secret data = %v, want no %q key", secret.Data, GitKnownHosts)
	}
	if len(secret.Labels) != 0 {
		t.Errorf("Secret labels = %v, want none", secret.Labels)
	}
	if len(store.calls) == 0 || store.calls[0] != "create/Secret/"+GitSecretName {
		t.Errorf("first resource call = %v, want the git Secret first", store.calls)
	}
}

func TestApplyConfigSetCreatesGitSecretWithKnownHosts(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("private-key"),
			GitKnownHosts: []byte("known-hosts"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if got := string(secret.Data[GitKnownHosts]); got != "known-hosts" {
		t.Errorf("Secret %q = %q, want known-hosts", GitKnownHosts, got)
	}
}

func TestApplyConfigSetFillsGitSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Data: map[string][]byte{
			GitKnownHosts: []byte("old-hosts"),
			"extra":       []byte("keep"),
		},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("private-key"),
			GitKnownHosts: []byte("new-hosts"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeSSHAuth {
		t.Errorf("Secret type = %q, want %q", secret.Type, corev1.SecretTypeSSHAuth)
	}
	if got := string(secret.Data[GitPrivateKey]); got != "private-key" {
		t.Errorf("Secret %q = %q, want private-key", GitPrivateKey, got)
	}
	if got := string(secret.Data[GitKnownHosts]); got != "old-hosts" {
		t.Errorf("Secret %q = %q, want old-hosts", GitKnownHosts, got)
	}
	if got := string(secret.Data["extra"]); got != "keep" {
		t.Errorf("Secret extra data = %q, want keep", got)
	}
	if !containsString(store.calls, "update/Secret/"+GitSecretName) {
		t.Errorf("calls = %v, want an update of the git Secret", store.calls)
	}
}

func TestApplyConfigSetKeepsExistingOpaqueGitSecretType(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{GitKnownHosts: []byte("existing-hosts")},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("private-key"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want unchanged %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[GitPrivateKey]); got != "private-key" {
		t.Errorf("Secret %q = %q, want private-key", GitPrivateKey, got)
	}
}

func TestApplyConfigSetKeepsExistingSSHGitSecretType(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Type:       corev1.SecretTypeSSHAuth,
		Data:       map[string][]byte{GitPrivateKey: []byte("existing-key")},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:                 set,
			Identity:            renderTestIdentity(),
			Cluster:             renderTestClusterConfig(),
			GitHubAppID:         []byte("123456"),
			GitHubAppPrivateKey: []byte("app-key"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeSSHAuth {
		t.Errorf("Secret type = %q, want unchanged %q", secret.Type, corev1.SecretTypeSSHAuth)
	}
	if got := string(secret.Data[GitHubAppID]); got != "123456" {
		t.Errorf("Secret %q = %q, want 123456", GitHubAppID, got)
	}
	if got := string(secret.Data[GitHubAppPrivateKey]); got != "app-key" {
		t.Errorf("Secret %q = %q, want app-key", GitHubAppPrivateKey, got)
	}
}

func TestApplyConfigSetLeavesCompleteGitSecretUnchanged(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      GitSecretName,
			Namespace: cfg.Namespace,
			Labels:    ResourceLabels(renderTestIdentity(), cfg.Name),
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			GitPrivateKey: []byte("existing-key"),
			GitKnownHosts: []byte("existing-hosts"),
		},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("new-key"),
			GitKnownHosts: []byte("new-hosts"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want unchanged %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[GitPrivateKey]); got != "existing-key" {
		t.Errorf("Secret %q = %q, want existing-key", GitPrivateKey, got)
	}
	if got := string(secret.Data[GitKnownHosts]); got != "existing-hosts" {
		t.Errorf("Secret %q = %q, want existing-hosts", GitKnownHosts, got)
	}
	for _, call := range store.calls {
		if call == "create/Secret/"+GitSecretName ||
			call == "update/Secret/"+GitSecretName ||
			call == "delete/Secret/"+GitSecretName {
			t.Errorf("apply changed the complete git Secret: %s", call)
		}
	}
}

func TestApplyConfigSetAcceptsExistingGitHubAppCredentials(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			GitHubAppID:         []byte("123456"),
			GitHubAppPrivateKey: []byte("private-key"),
		},
	})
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[GitHubAppID]); got != "123456" {
		t.Errorf("Secret %q = %q, want 123456", GitHubAppID, got)
	}
	if got := string(secret.Data[GitHubAppPrivateKey]); got != "private-key" {
		t.Errorf("Secret %q = %q, want private-key", GitHubAppPrivateKey, got)
	}
	for _, call := range store.calls {
		if call == "create/Secret/"+GitSecretName || call == "update/Secret/"+GitSecretName {
			t.Errorf("apply changed the complete git Secret: %s", call)
		}
	}
}

func TestApplyConfigSetAcceptsMixedGitCredentials(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
  - uri: https://github.com/zon/other
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			GitPrivateKey:       []byte("ssh-key"),
			GitHubAppID:         []byte("123456"),
			GitHubAppPrivateKey: []byte("app-key"),
		},
	})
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if got := string(secret.Data[GitPrivateKey]); got != "ssh-key" {
		t.Errorf("Secret %q = %q, want ssh-key", GitPrivateKey, got)
	}
	if got := string(secret.Data[GitHubAppID]); got != "123456" {
		t.Errorf("Secret %q = %q, want 123456", GitHubAppID, got)
	}
	if got := string(secret.Data[GitHubAppPrivateKey]); got != "app-key" {
		t.Errorf("Secret %q = %q, want app-key", GitHubAppPrivateKey, got)
	}
	for _, call := range store.calls {
		if call == "create/Secret/"+GitSecretName || call == "update/Secret/"+GitSecretName {
			t.Errorf("apply changed the complete git Secret: %s", call)
		}
	}
}

func TestApplyConfigSetRequiresGitHubAppID(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Data:       map[string][]byte{GitHubAppPrivateKey: []byte("private-key")},
	})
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing github-app-id error")
	}
	for _, part := range []string{cfg.Namespace, GitSecretName, GitHubAppID, "--github-app-id"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing github-app-id failure", store.calls)
	}
}

func TestApplyConfigSetRequiresGitHubAppPrivateKey(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Data:       map[string][]byte{GitHubAppID: []byte("123456")},
	})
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing github-app-private-key error")
	}
	for _, part := range []string{cfg.Namespace, GitSecretName, GitHubAppPrivateKey, "--github-app-private-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing github-app-private-key failure", store.calls)
	}
}

func TestApplyConfigSetRequiresGitHubAppSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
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
		t.Fatal("ApplyConfigSet() error = nil, want a missing git Secret error")
	}
	for _, part := range []string{cfg.Namespace, GitSecretName, GitHubAppID, "--github-app-id"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.calls) != 0 {
		t.Errorf("resource calls = %v, want none before the missing git Secret failure", store.calls)
	}
}

func TestApplyConfigSetCreatesGitHubAppSecret(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:                 set,
			Identity:            renderTestIdentity(),
			Cluster:             renderTestClusterConfig(),
			GitHubAppID:         []byte("123456"),
			GitHubAppPrivateKey: []byte("private-key"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[GitHubAppID]); got != "123456" {
		t.Errorf("Secret %q = %q, want 123456", GitHubAppID, got)
	}
	if got := string(secret.Data[GitHubAppPrivateKey]); got != "private-key" {
		t.Errorf("Secret %q = %q, want private-key", GitHubAppPrivateKey, got)
	}
	if _, ok := secret.Data[GitPrivateKey]; ok {
		t.Errorf("Secret data = %v, want no %q key", secret.Data, GitPrivateKey)
	}
	if len(secret.Labels) != 0 {
		t.Errorf("Secret labels = %v, want none", secret.Labels)
	}
	if len(store.calls) == 0 || store.calls[0] != "create/Secret/"+GitSecretName {
		t.Errorf("first resource call = %v, want the git Secret first", store.calls)
	}
}

func TestApplyConfigSetFillsOnlyMissingGitSecretKeys(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
  - uri: https://github.com/zon/other
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	store.addSecret(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: cfg.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			GitPrivateKey: []byte("existing-ssh-key"),
			GitKnownHosts: []byte("existing-hosts"),
			GitHubAppID:   []byte("old-id"),
			"extra":       []byte("keep"),
		},
	})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:                 set,
			Identity:            renderTestIdentity(),
			Cluster:             renderTestClusterConfig(),
			GitPrivateKey:       []byte("new-ssh-key"),
			GitKnownHosts:       []byte("new-hosts"),
			GitHubAppID:         []byte("new-id"),
			GitHubAppPrivateKey: []byte("new-app-key"),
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

	secret := storedGitSecret(t, store, cfg.Namespace)
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[GitPrivateKey]); got != "existing-ssh-key" {
		t.Errorf("Secret %q = %q, want existing-ssh-key", GitPrivateKey, got)
	}
	if got := string(secret.Data[GitKnownHosts]); got != "existing-hosts" {
		t.Errorf("Secret %q = %q, want existing-hosts", GitKnownHosts, got)
	}
	if got := string(secret.Data[GitHubAppID]); got != "old-id" {
		t.Errorf("Secret %q = %q, want old-id", GitHubAppID, got)
	}
	if got := string(secret.Data[GitHubAppPrivateKey]); got != "new-app-key" {
		t.Errorf("Secret %q = %q, want new-app-key", GitHubAppPrivateKey, got)
	}
	if got := string(secret.Data["extra"]); got != "keep" {
		t.Errorf("Secret extra data = %q, want keep", got)
	}
	if !containsString(store.calls, "update/Secret/"+GitSecretName) {
		t.Errorf("calls = %v, want an update of the git Secret", store.calls)
	}
}

func TestApplyConfigSetCreatesGitHubAppSecretInEveryRepoNamespace(t *testing.T) {
	orders := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	billing := renderTestConfig(t, "billing", `
namespace: billing
image:
  repository: ghcr.io/zon/work
repos:
  - uri: https://github.com/zon/octoba
triggers:
  billing.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: orders.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(orders.Namespace)
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: billing.Namespace}})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(orders.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:                 set,
			Identity:            renderTestIdentity(),
			Cluster:             renderTestClusterConfig(),
			GitHubAppID:         []byte("123456"),
			GitHubAppPrivateKey: []byte("private-key"),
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

	for _, namespace := range []string{orders.Namespace, billing.Namespace} {
		secret := storedGitSecret(t, store, namespace)
		if secret.Type != corev1.SecretTypeOpaque {
			t.Errorf("Secret in %q type = %q, want %q", namespace, secret.Type, corev1.SecretTypeOpaque)
		}
		if got := string(secret.Data[GitHubAppID]); got != "123456" {
			t.Errorf("Secret in %q key = %q, want 123456", namespace, got)
		}
		if got := string(secret.Data[GitHubAppPrivateKey]); got != "private-key" {
			t.Errorf("Secret in %q private key = %q, want private-key", namespace, got)
		}
	}
}

func TestApplyConfigSetCreatesGitSecretInEveryRepoNamespace(t *testing.T) {
	orders := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	billing := renderTestConfig(t, "billing", `
namespace: billing
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  billing.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{orders, billing}, OctobaNamespace: orders.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(orders.Namespace)
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: billing.Namespace}})
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(orders.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}

	err := ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:           set,
			Identity:      renderTestIdentity(),
			Cluster:       renderTestClusterConfig(),
			GitPrivateKey: []byte("private-key"),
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

	for _, namespace := range []string{orders.Namespace, billing.Namespace} {
		secret := storedGitSecret(t, store, namespace)
		if got := string(secret.Data[GitPrivateKey]); got != "private-key" {
			t.Errorf("Secret in %q key = %q, want private-key", namespace, got)
		}
	}
}

func storedGitSecret(t *testing.T, store *memoryResourceStore, namespace string) *corev1.Secret {
	t.Helper()

	resource, ok := store.objects[resourceKey{kind: SecretKind, namespace: namespace, name: GitSecretName}]
	if !ok {
		t.Fatalf("git Secret not found in namespace %q", namespace)
	}
	secret, ok := resource.Object.(*corev1.Secret)
	if !ok {
		t.Fatalf("git Secret object = %T, want *corev1.Secret", resource.Object)
	}
	return secret
}

func TestApplyConfigSetCreatesNoRoleBindingsOrSecretCopies(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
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
	if err != nil {
		t.Fatalf("ApplyConfigSet() error = %v", err)
	}

	for _, resource := range store.objects {
		switch resource.Kind {
		case RoleBindingKind:
			t.Errorf("apply created RoleBinding %q", resource.Name)
		case SecretKind:
			if resource.Name != NATSSecretName {
				t.Errorf("apply created Secret %q, want only the chart's %q", resource.Name, NATSSecretName)
			}
		}
	}
}

func TestApplyConfigSetReapplyConverges(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
`)
	set := &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace}
	store := newMemoryResourceStoreWithNATSSecret(cfg.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(cfg.OctobaNamespace)
	stream := &fakeStreamClient{
		config: nats.StreamConfig{Name: "octoba"},
	}
	inputs := ApplyInputs{
		Set:      set,
		Identity: renderTestIdentity(),
		Cluster:  renderTestClusterConfig(),
		Secret:   &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: cfg.OctobaNamespace}},
	}
	runtime := ApplyRuntime{
		Resources:    store,
		Stream:       stream,
		Leases:       leases,
		LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
	}

	if err := ApplyConfigSet(context.Background(), inputs, runtime); err != nil {
		t.Fatalf("first ApplyConfigSet() error = %v", err)
	}
	created := len(store.objects)
	if created == 0 {
		t.Fatal("first apply created no resources")
	}
	if len(store.calls) == 0 {
		t.Fatal("first apply made no resource calls")
	}

	store.calls = nil
	if err := ApplyConfigSet(context.Background(), inputs, runtime); err != nil {
		t.Fatalf("second ApplyConfigSet() error = %v", err)
	}

	if len(store.objects) != created {
		t.Errorf("resources after reapply = %d, want %d", len(store.objects), created)
	}
	for _, call := range store.calls {
		if strings.HasPrefix(call, "create/") {
			t.Errorf("reapply made a create call: %s", call)
		}
		if strings.HasPrefix(call, "delete/") {
			t.Errorf("reapply made a delete call: %s", call)
		}
	}
	if len(store.calls) == 0 {
		t.Error("reapply made no update calls")
	}
}

func TestApplyConfigSetPrunesRemovedResources(t *testing.T) {
	oldConfig := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
  orders.removed:
    name: orders-removed
    command: [run]
`)
	newConfig := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    name: orders-created
    command: [run]
`)
	store := newMemoryResourceStoreWithNATSSecret(oldConfig.Namespace)
	leases := fake.NewSimpleClientset().CoordinationV1().Leases(oldConfig.OctobaNamespace)
	stream := &fakeStreamClient{config: nats.StreamConfig{Name: "octoba"}}
	runtime := ApplyRuntime{
		Resources:    store,
		Stream:       stream,
		Leases:       leases,
		LeaseOptions: StreamLeaseOptions{Holder: "test", Wait: 1},
	}
	inputs := ApplyInputs{
		Identity: renderTestIdentity(),
		Cluster:  renderTestClusterConfig(),
		Secret:   &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: oldConfig.OctobaNamespace}},
	}

	inputs.Set = &config.Set{Configs: []*config.Config{oldConfig}, OctobaNamespace: oldConfig.OctobaNamespace}
	if err := ApplyConfigSet(context.Background(), inputs, runtime); err != nil {
		t.Fatalf("first ApplyConfigSet() error = %v", err)
	}

	store.calls = nil
	inputs.Set = &config.Set{Configs: []*config.Config{newConfig}, OctobaNamespace: newConfig.OctobaNamespace}
	if err := ApplyConfigSet(context.Background(), inputs, runtime); err != nil {
		t.Fatalf("second ApplyConfigSet() error = %v", err)
	}

	want := []string{
		"delete/ConfigMap/orders-removed-work",
		"delete/WorkflowTemplate/orders-removed",
	}
	for _, call := range want {
		if !containsString(store.calls, call) {
			t.Errorf("calls = %v, want %q", store.calls, call)
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestKubernetesResourceStoreCreatesUpdatesAndDeletes(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewKubernetesResourceStore(client, nil)
	ctx := context.Background()
	configMap := testConfigMap("orders", "orders-work")

	if err := store.Create(ctx, configMap); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	created, err := client.CoreV1().ConfigMaps("orders").Get(ctx, "orders-work", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get created ConfigMap: %v", err)
	}
	if created.Name != "orders-work" {
		t.Errorf("created ConfigMap name = %q, want orders-work", created.Name)
	}

	configMap.Object.(*corev1.ConfigMap).Data = map[string]string{"work.yaml": "updated"}
	if err := store.Update(ctx, configMap); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	updated, err := client.CoreV1().ConfigMaps("orders").Get(ctx, "orders-work", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated ConfigMap: %v", err)
	}
	if updated.Data["work.yaml"] != "updated" {
		t.Errorf("updated data = %v, want updated", updated.Data)
	}

	if err := store.Delete(ctx, configMap); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps("orders").Get(ctx, "orders-work", metav1.GetOptions{}); err == nil {
		t.Error("ConfigMap still exists after Delete()")
	}
}

func TestKubernetesResourceStoreUpdatePreservesUnmanagedMetadata(t *testing.T) {
	ctx := context.Background()
	managedOwner := metav1.OwnerReference{
		APIVersion: "octoba.io/v1alpha1",
		Kind:       "OctobaConfig",
		Name:       "orders",
		UID:        "managed-uid",
	}
	externalOwner := metav1.OwnerReference{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Name:       "external",
		UID:        "external-uid",
	}
	existingMeta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:            name,
			Namespace:       "orders",
			Annotations:     map[string]string{RepositoryAnnotation: "repo/old", "external.example.com/note": "keep"},
			Finalizers:      []string{"external.example.com/cleanup"},
			OwnerReferences: []metav1.OwnerReference{managedOwner, externalOwner},
		}
	}
	desiredMeta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:            name,
			Namespace:       "orders",
			Annotations:     map[string]string{RepositoryAnnotation: "repo/new"},
			OwnerReferences: []metav1.OwnerReference{managedOwner},
		}
	}

	cases := []struct {
		name     string
		existing runtime.Object
		resource func() Resource
		get      func(context.Context, *fake.Clientset) (metav1.Object, error)
	}{
		{
			name:     "ConfigMap",
			existing: &corev1.ConfigMap{ObjectMeta: existingMeta("orders-work")},
			resource: func() Resource {
				return configMapResource(&corev1.ConfigMap{ObjectMeta: desiredMeta("orders-work")})
			},
			get: func(ctx context.Context, client *fake.Clientset) (metav1.Object, error) {
				return client.CoreV1().ConfigMaps("orders").Get(ctx, "orders-work", metav1.GetOptions{})
			},
		},
		{
			name:     "RoleBinding",
			existing: &rbacv1.RoleBinding{ObjectMeta: existingMeta("orders-dispatcher")},
			resource: func() Resource {
				return roleBindingResource(&rbacv1.RoleBinding{ObjectMeta: desiredMeta("orders-dispatcher")})
			},
			get: func(ctx context.Context, client *fake.Clientset) (metav1.Object, error) {
				return client.RbacV1().RoleBindings("orders").Get(ctx, "orders-dispatcher", metav1.GetOptions{})
			},
		},
		{
			name:     "Secret",
			existing: &corev1.Secret{ObjectMeta: existingMeta("orders-nats")},
			resource: func() Resource {
				return secretResource(&corev1.Secret{ObjectMeta: desiredMeta("orders-nats")})
			},
			get: func(ctx context.Context, client *fake.Clientset) (metav1.Object, error) {
				return client.CoreV1().Secrets("orders").Get(ctx, "orders-nats", metav1.GetOptions{})
			},
		},
	}
	wantAnnotations := map[string]string{RepositoryAnnotation: "repo/new", "external.example.com/note": "keep"}
	wantFinalizers := []string{"external.example.com/cleanup"}
	wantOwnerReferences := []metav1.OwnerReference{managedOwner, externalOwner}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(test.existing)
			store := NewKubernetesResourceStore(client, nil)
			if err := store.Update(ctx, test.resource()); err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			updated, err := test.get(ctx, client)
			if err != nil {
				t.Fatalf("get updated %s: %v", test.name, err)
			}
			if !reflect.DeepEqual(updated.GetAnnotations(), wantAnnotations) {
				t.Errorf("annotations = %v, want %v", updated.GetAnnotations(), wantAnnotations)
			}
			if !reflect.DeepEqual(updated.GetFinalizers(), wantFinalizers) {
				t.Errorf("finalizers = %v, want %v", updated.GetFinalizers(), wantFinalizers)
			}
			if !reflect.DeepEqual(updated.GetOwnerReferences(), wantOwnerReferences) {
				t.Errorf("ownerReferences = %+v, want %+v", updated.GetOwnerReferences(), wantOwnerReferences)
			}
		})
	}
}

func TestKubernetesResourceStoreHandlesWorkflowTemplates(t *testing.T) {
	client := fake.NewSimpleClientset()
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			workflowTemplateResource: "WorkflowTemplateList",
		},
	)
	store := NewKubernetesResourceStore(client, dynamicClient)
	ctx := context.Background()
	template := &WorkflowTemplate{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "orders-created",
			Namespace:   "orders",
			Labels:      map[string]string{ManagedByLabel: managedByValue},
			Annotations: map[string]string{RepositoryAnnotation: "example.com/orders"},
		},
		Spec: WorkflowTemplateSpec{
			Entrypoint:      "main",
			Synchronization: &Synchronization{Mutexes: []Mutex{{Name: "orders"}}},
		},
	}
	resource := Resource{
		APIVersion: WorkflowTemplateAPIVersion,
		Kind:       WorkflowTemplateKind,
		Namespace:  template.Namespace,
		Name:       template.Name,
		Labels:     template.Labels,
		Object:     template,
	}

	if err := store.Create(ctx, resource); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	existing, err := store.ListExisting(ctx, []string{"orders"})
	if err != nil {
		t.Fatalf("ListExisting() error = %v", err)
	}
	if len(existing.WorkflowTemplates) != 1 || existing.WorkflowTemplates[0].Name != "orders-created" {
		t.Errorf("WorkflowTemplates = %+v, want orders-created", existing.WorkflowTemplates)
	}

	stored, err := dynamicClient.Resource(workflowTemplateResource).Namespace("orders").Get(ctx, "orders-created", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get created WorkflowTemplate: %v", err)
	}
	if err := unstructured.SetNestedField(stored.Object, int64(600), "spec", "startingDeadlineSeconds"); err != nil {
		t.Fatalf("set startingDeadlineSeconds: %v", err)
	}
	if err := unstructured.SetNestedStringSlice(stored.Object, []string{"example.com/keep"}, "metadata", "finalizers"); err != nil {
		t.Fatalf("set finalizers: %v", err)
	}
	addStringMapEntry(t, stored, "keep", "metadata", "labels", "example.com/extra")
	addStringMapEntry(t, stored, "keep", "metadata", "annotations", "example.com/extra")
	if _, err := dynamicClient.Resource(workflowTemplateResource).Namespace("orders").Update(ctx, stored, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("set stored WorkflowTemplate metadata: %v", err)
	}

	template.Labels[InstanceLabel] = "orders"
	template.Spec = WorkflowTemplateSpec{Entrypoint: "updated"}
	if err := store.Update(ctx, resource); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	updated, err := dynamicClient.Resource(workflowTemplateResource).Namespace("orders").Get(ctx, "orders-created", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated WorkflowTemplate: %v", err)
	}
	labels := updated.GetLabels()
	if labels[InstanceLabel] != "orders" {
		t.Errorf("instance label = %q, want orders", labels[InstanceLabel])
	}
	if labels["example.com/extra"] != "keep" {
		t.Errorf("extra label = %q, want keep", labels["example.com/extra"])
	}
	annotations := updated.GetAnnotations()
	if annotations[RepositoryAnnotation] != "example.com/orders" || annotations["example.com/extra"] != "keep" {
		t.Errorf("annotations = %v, want rendered and extra annotations", annotations)
	}
	if got := updated.GetFinalizers(); !reflect.DeepEqual(got, []string{"example.com/keep"}) {
		t.Errorf("finalizers = %v, want example.com/keep", got)
	}
	if got, found, err := unstructured.NestedString(updated.Object, "spec", "entrypoint"); err != nil || !found || got != "updated" {
		t.Errorf("spec.entrypoint = %q, found = %v, err = %v, want updated", got, found, err)
	}
	if _, found, err := unstructured.NestedFieldNoCopy(updated.Object, "spec", "synchronization"); err != nil || found {
		t.Errorf("spec.synchronization found = %v, err = %v, want absent", found, err)
	}
	if got, found, err := unstructured.NestedFieldNoCopy(updated.Object, "spec", "startingDeadlineSeconds"); err != nil || !found || got != int64(600) {
		t.Errorf("spec.startingDeadlineSeconds = %v, found = %v, err = %v, want 600", got, found, err)
	}

	if err := store.Delete(ctx, resource); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	existing, err = store.ListExisting(ctx, []string{"orders"})
	if err != nil {
		t.Fatalf("ListExisting() after delete error = %v", err)
	}
	if len(existing.WorkflowTemplates) != 0 {
		t.Errorf("WorkflowTemplates after delete = %+v, want none", existing.WorkflowTemplates)
	}
}

func addStringMapEntry(t *testing.T, object *unstructured.Unstructured, value string, fields ...string) {
	t.Helper()
	keys := fields[:len(fields)-1]
	key := fields[len(fields)-1]
	values, _, err := unstructured.NestedStringMap(object.Object, keys...)
	if err != nil {
		t.Fatalf("get string map %v: %v", keys, err)
	}
	if values == nil {
		values = make(map[string]string)
	}
	values[key] = value
	if err := unstructured.SetNestedStringMap(object.Object, values, keys...); err != nil {
		t.Fatalf("set string map %v: %v", keys, err)
	}
}

func testConfigMap(namespace, name string) Resource {
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
	}
	return configMapResource(configMap)
}

type memoryResourceStore struct {
	objects map[resourceKey]Resource
	calls   []string
}

func newMemoryResourceStore() *memoryResourceStore {
	return &memoryResourceStore{objects: make(map[resourceKey]Resource)}
}

func (s *memoryResourceStore) ListExisting(context.Context, []string) (ExistingResources, error) {
	var existing ExistingResources
	for _, resource := range s.objects {
		switch object := resource.Object.(type) {
		case *WorkflowTemplate:
			existing.WorkflowTemplates = append(existing.WorkflowTemplates, copyWorkflowTemplate(object))
		case *corev1.ConfigMap:
			existing.ConfigMaps = append(existing.ConfigMaps, object.DeepCopy())
		case *rbacv1.RoleBinding:
			existing.RoleBindings = append(existing.RoleBindings, object.DeepCopy())
		case *corev1.Secret:
			existing.Secrets = append(existing.Secrets, object.DeepCopy())
		}
	}
	return existing, nil
}

func (s *memoryResourceStore) ListCronWorkflows(context.Context, []string) ([]*CronWorkflow, error) {
	var cronWorkflows []*CronWorkflow
	for _, resource := range s.objects {
		if cronWorkflow, ok := resource.Object.(*CronWorkflow); ok {
			cronWorkflows = append(cronWorkflows, cronWorkflow)
		}
	}
	return cronWorkflows, nil
}

func newMemoryResourceStoreWithNATSSecret(namespace string) *memoryResourceStore {
	store := newMemoryResourceStore()
	store.addSecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: namespace}})
	return store
}

func (s *memoryResourceStore) addSecret(secret *corev1.Secret) {
	resource := secretResource(secret)
	s.objects[resource.key()] = resource
}

func (s *memoryResourceStore) Create(_ context.Context, resource Resource) error {
	s.calls = append(s.calls, "create/"+resource.Kind+"/"+resource.Name)
	s.objects[resource.key()] = copyResource(resource)
	return nil
}

func (s *memoryResourceStore) Update(_ context.Context, resource Resource) error {
	s.calls = append(s.calls, "update/"+resource.Kind+"/"+resource.Name)
	s.objects[resource.key()] = copyResource(resource)
	return nil
}

func (s *memoryResourceStore) Delete(_ context.Context, resource Resource) error {
	s.calls = append(s.calls, "delete/"+resource.Kind+"/"+resource.Name)
	delete(s.objects, resource.key())
	return nil
}

func copyResource(resource Resource) Resource {
	copied := resource
	switch object := resource.Object.(type) {
	case *WorkflowTemplate:
		copied.Object = copyWorkflowTemplate(object)
	case *corev1.ConfigMap:
		copied.Object = object.DeepCopy()
	case *rbacv1.RoleBinding:
		copied.Object = object.DeepCopy()
	case *corev1.Secret:
		copied.Object = object.DeepCopy()
	}
	return copied
}

func copyWorkflowTemplate(template *WorkflowTemplate) *WorkflowTemplate {
	copied := *template
	return &copied
}
