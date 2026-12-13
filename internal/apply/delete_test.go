package apply

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDeleteOctobaConfigDeletesConfigAndOpenCodeSecret(t *testing.T) {
	cfg := deleteTestConfig(t, "config", "orders")
	identity := renderTestIdentity()
	openCode := deleteTestOpenCodeSecret(identity, cfg)
	git := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      GitSecretName,
		Namespace: cfg.Namespace,
	}}
	nats := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      NATSSecretName,
		Namespace: cfg.Namespace,
	}}
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      "source",
		Namespace: cfg.OctobaNamespace,
	}}
	roleBinding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
		Name:      "octoba-workflow",
		Namespace: cfg.Namespace,
	}}
	client := fake.NewSimpleClientset(openCode, git, nats, source, roleBinding)
	configs := &fakeDeleteConfigClient{
		objects: map[string]*OctobaConfig{
			deleteTestKey(cfg.Namespace, identity.Identifier): {
				ObjectMeta: metav1.ObjectMeta{
					Name:       identity.Identifier,
					Namespace:  cfg.Namespace,
					Finalizers: []string{OctobaConfigFinalizer},
				},
			},
		},
		keepUntilPoll: 1,
	}

	err := DeleteOctobaConfig(
		context.Background(),
		DeleteInputs{
			Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace},
			Identity: identity,
		},
		DeleteRuntime{Client: client, Configs: configs, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("DeleteOctobaConfig() error = %v", err)
	}

	if len(configs.deleted) != 1 || configs.deleted[0] != cfg.Namespace+"/"+identity.Identifier {
		t.Errorf("deleted configs = %v, want the repository OctobaConfig", configs.deleted)
	}
	if configs.gets < 2 {
		t.Errorf("gets = %d, want delete to wait for the finalizer", configs.gets)
	}
	if _, err := client.CoreV1().Secrets(cfg.Namespace).Get(context.Background(), openCode.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("OpenCode Secret still exists or get error = %v", err)
	}
	for _, secret := range []*corev1.Secret{git, nats, source} {
		if _, err := client.CoreV1().Secrets(secret.Namespace).Get(context.Background(), secret.Name, metav1.GetOptions{}); err != nil {
			t.Errorf("shared Secret %q was deleted: %v", secret.Name, err)
		}
	}
	if _, err := client.RbacV1().RoleBindings(cfg.Namespace).Get(context.Background(), roleBinding.Name, metav1.GetOptions{}); err != nil {
		t.Errorf("chart RoleBinding was deleted: %v", err)
	}
}

func TestDeleteOctobaConfigIsIdempotent(t *testing.T) {
	cfg := deleteTestConfig(t, "config", "orders")
	configs := &fakeDeleteConfigClient{objects: map[string]*OctobaConfig{}}

	err := DeleteOctobaConfig(
		context.Background(),
		DeleteInputs{
			Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace},
			Identity: renderTestIdentity(),
		},
		DeleteRuntime{
			Configs:      configs,
			PollInterval: time.Millisecond,
			Timeout:      time.Second,
		},
	)
	if err != nil {
		t.Fatalf("DeleteOctobaConfig() error = %v", err)
	}
	if len(configs.deleted) != 0 {
		t.Errorf("deleted configs = %v, want no delete call for a missing config", configs.deleted)
	}
}

func TestOctobaConfigStoreDeleteUsesBackgroundPropagation(t *testing.T) {
	object := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": OctobaConfigAPIVersion,
		"kind":       OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":      "zon-orders-1a2b3c4d",
			"namespace": "orders",
		},
	}}
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
		},
		object,
	)
	store := NewOctobaConfigStore(dynamicClient)

	if err := store.Delete(context.Background(), "orders", "zon-orders-1a2b3c4d"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := dynamicClient.Resource(octobaConfigResource).Namespace("orders").Get(
		context.Background(),
		"zon-orders-1a2b3c4d",
		metav1.GetOptions{},
	); !apierrors.IsNotFound(err) {
		t.Errorf("OctobaConfig still exists or get error = %v", err)
	}
	assertBackgroundDelete(t, dynamicClient.Actions(), octobaConfigResource.Resource)
}

func TestDeleteOctobaConfigTimesOutWaitingForFinalizer(t *testing.T) {
	cfg := deleteTestConfig(t, "config", "orders")
	identity := renderTestIdentity()
	configs := &fakeDeleteConfigClient{
		objects: map[string]*OctobaConfig{
			deleteTestKey(cfg.Namespace, identity.Identifier): {
				ObjectMeta: metav1.ObjectMeta{
					Name:       identity.Identifier,
					Namespace:  cfg.Namespace,
					Finalizers: []string{OctobaConfigFinalizer},
				},
			},
		},
		keepUntilPoll: -1,
	}

	err := DeleteOctobaConfig(
		context.Background(),
		DeleteInputs{
			Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace},
			Identity: identity,
		},
		DeleteRuntime{
			Configs:      configs,
			PollInterval: time.Millisecond,
			Timeout:      10 * time.Millisecond,
		},
	)
	if err == nil {
		t.Fatal("DeleteOctobaConfig() error = nil, want a finalizer timeout")
	}
	for _, part := range []string{"finalizer", identity.Identifier, cfg.Namespace} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func TestDeleteOctobaConfigDoesNotTouchStreamOrWorkflows(t *testing.T) {
	cfg := deleteTestConfig(t, "config", "orders")
	identity := renderTestIdentity()
	configs := &fakeDeleteConfigClient{
		objects: map[string]*OctobaConfig{
			deleteTestKey(cfg.Namespace, identity.Identifier): {
				ObjectMeta: metav1.ObjectMeta{
					Name:      identity.Identifier,
					Namespace: cfg.Namespace,
				},
			},
		},
	}

	err := DeleteOctobaConfig(
		context.Background(),
		DeleteInputs{
			Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: cfg.OctobaNamespace},
			Identity: identity,
		},
		DeleteRuntime{Configs: configs, Timeout: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("DeleteOctobaConfig() error = %v", err)
	}
	if len(configs.deleted) != 1 {
		t.Fatalf("deleted = %v, want the OctobaConfig", configs.deleted)
	}
	for _, key := range configs.deleted {
		if strings.Contains(key, "stream") || strings.Contains(key, "workflow") {
			t.Errorf("delete removed %q, want only the OctobaConfig", key)
		}
	}
}

func deleteTestConfig(t *testing.T, name, namespace string) *config.Config {
	t.Helper()
	return renderTestConfig(t, name, `
namespace: `+namespace+`
octobaNamespace: flows
image:
  repository: ghcr.io/zon/work
triggers:
  `+name+`.created:
    command: [run]
`)
}

func deleteTestOpenCodeSecret(identity repository.Identity, cfg *config.Config) *corev1.Secret {
	secret := openCodeTestSecret(cfg.Namespace, map[string]string{"anthropic": "key"})
	secret.Name = RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
	secret.Labels = ResourceLabels(identity, cfg.Name)
	secret.Labels[ComponentLabel] = OpenCodeComponent
	secret.Annotations = ResourceAnnotations(identity)
	return secret
}

func deleteTestKey(namespace, name string) string {
	return namespace + "/" + name
}

type fakeDeleteConfigClient struct {
	objects       map[string]*OctobaConfig
	deleted       []string
	gets          int
	keepUntilPoll int
	deleteErr     error
	getErr        error
}

func (f *fakeDeleteConfigClient) Get(_ context.Context, namespace, name string) (*OctobaConfig, error) {
	f.gets++
	if f.getErr != nil {
		return nil, f.getErr
	}
	key := deleteTestKey(namespace, name)
	cfg, ok := f.objects[key]
	if !ok {
		return nil, apierrors.NewNotFound(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			name,
		)
	}
	if f.keepUntilPoll >= 0 && f.gets > f.keepUntilPoll && len(f.deleted) > 0 {
		delete(f.objects, key)
		return nil, apierrors.NewNotFound(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			name,
		)
	}
	copied := *cfg
	return &copied, nil
}

func (f *fakeDeleteConfigClient) Delete(_ context.Context, namespace, name string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	key := deleteTestKey(namespace, name)
	if _, ok := f.objects[key]; !ok {
		return apierrors.NewNotFound(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			name,
		)
	}
	f.deleted = append(f.deleted, key)
	if f.keepUntilPoll < 0 {
		return nil
	}
	if f.keepUntilPoll == 0 {
		delete(f.objects, key)
	}
	return nil
}
