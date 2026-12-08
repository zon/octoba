package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestControllerReconcileListsAndReconcilesConfigs(t *testing.T) {
	cfg := testConfig()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		stored,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("Ready condition = %+v, want True Reconciled", condition)
	}

	templates, err := dynamicClient.Resource(octobaConfigResource).Namespace("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list OctobaConfigs: %v", err)
	}
	if len(templates.Items) != 1 {
		t.Errorf("OctobaConfigs = %d, want 1", len(templates.Items))
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps = %d, want 2", len(configMaps.Items))
	}
	for _, configMap := range configMaps.Items {
		if len(configMap.OwnerReferences) != 1 || configMap.OwnerReferences[0].Name != cfg.Name {
			t.Errorf("work ConfigMap %q owner = %+v", configMap.Name, configMap.OwnerReferences)
		}
	}
}

func TestNamespaceFromEnvironment(t *testing.T) {
	t.Run("environment", func(t *testing.T) {
		got, err := NamespaceFromEnvironment(func(name string) string {
			if name == EnvNamespace {
				return "octoba"
			}
			return ""
		})
		if err != nil {
			t.Fatalf("NamespaceFromEnvironment() error = %v", err)
		}
		if got != "octoba" {
			t.Errorf("namespace = %q, want octoba", got)
		}
	})

	t.Run("service account file", func(t *testing.T) {
		original := namespaceFile
		t.Cleanup(func() { namespaceFile = original })
		namespaceFile = filepath.Join(t.TempDir(), "namespace")
		if err := os.WriteFile(namespaceFile, []byte("from-file\n"), 0o600); err != nil {
			t.Fatalf("write namespace file: %v", err)
		}

		got, err := NamespaceFromEnvironment(func(string) string { return "" })
		if err != nil {
			t.Fatalf("NamespaceFromEnvironment() error = %v", err)
		}
		if got != "from-file" {
			t.Errorf("namespace = %q, want from-file", got)
		}
	})

	t.Run("missing", func(t *testing.T) {
		original := namespaceFile
		t.Cleanup(func() { namespaceFile = original })
		namespaceFile = filepath.Join(t.TempDir(), "missing")

		if _, err := NamespaceFromEnvironment(func(string) string { return "" }); err == nil {
			t.Fatal("NamespaceFromEnvironment() error = nil, want missing namespace")
		}
	})
}

func TestControllerReconcileWritesMissingSecretStatus(t *testing.T) {
	cfg := testConfig()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)

	kubernetesClient := fake.NewSimpleClientset(testClusterConfigMap(t))
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		stored,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile() error = nil, want a missing Secret")
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "False" || condition.Reason != ReasonMissingSecret {
		t.Errorf("Ready condition = %+v, want False MissingSecret", condition)
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 0 {
		t.Errorf("work ConfigMaps = %d, want 0", len(configMaps.Items))
	}
}

func testClusterConfigMap(t *testing.T) *corev1.ConfigMap {
	t.Helper()
	data := `repoNamespaces:
- orders
nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: basic
  tls: false
  stream: octoba
limits:
  natsPayload: 1M
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 24h
`
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.ConfigMapName,
			Namespace: "octoba",
		},
		Data: map[string]string{bootstrap.ConfigMapKey: data},
	}
}

func testControllerSecrets() []runtime.Object {
	return []runtime.Object{
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: "orders"},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: "orders"},
			Data:       map[string][]byte{apply.GitPrivateKey: []byte("key")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: "orders"},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "workflow-secret", Namespace: "orders"},
			Data:       map[string][]byte{"key": []byte("value")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "orders-opencode", Namespace: "orders"},
			Data:       map[string][]byte{apply.OpenCodeConfigKey: []byte("{}")},
		},
	}
}
