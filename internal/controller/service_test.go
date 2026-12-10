package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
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

func TestControllerReconcileContinuesAfterOneConfigFails(t *testing.T) {
	good := testConfig()
	bad := testConfig()
	bad.Name = "bad-config"
	bad.UID = "bad-uid"
	bad.Spec.OpenCodeSecret = "missing-opencode"

	storedBad := storedConfig(t, bad)
	storedGood := storedConfig(t, good)

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedBad, storedGood,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background(), bad, good); err == nil {
		t.Fatal("Reconcile() error = nil, want the failing config error")
	}

	failed, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", bad.Name)
	if err != nil {
		t.Fatalf("get failed OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(failed)
	if !ok || condition.Status != "False" || condition.Reason != ReasonMissingSecret {
		t.Errorf("failed Ready condition = %+v, want False MissingSecret", condition)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", good.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok = ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("reconciled Ready condition = %+v, want True Reconciled", condition)
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps = %d, want the 2 from the valid config", len(configMaps.Items))
	}
}

func TestControllerRunContinuesAfterOneConfigFails(t *testing.T) {
	good := testConfig()
	bad := testConfig()
	bad.Name = "bad-config"
	bad.UID = "bad-uid"
	bad.Spec.OpenCodeSecret = "missing-opencode"

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, bad), storedConfig(t, good),
	)
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		failed, badErr := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", bad.Name)
		reconciled, goodErr := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", good.Name)
		failedReady, failedOK := ReadyCondition(failed)
		reconciledReady, reconciledOK := ReadyCondition(reconciled)
		if badErr == nil && goodErr == nil && failedOK && reconciledOK &&
			failedReady.Status == "False" && failedReady.Reason == ReasonMissingSecret &&
			reconciledReady.Status == "True" && reconciledReady.Reason == ReasonReconciled {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf(
				"controller did not reconcile both configs: failed=%+v good=%+v errors=%v/%v",
				failedReady,
				reconciledReady,
				badErr,
				goodErr,
			)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func TestControllerRunWatchesOctobaConfigsClusterWide(t *testing.T) {
	allowed := testConfig()
	outside := testConfig()
	outside.Name = "github.com-zon-other"
	outside.Namespace = "other"
	outside.UID = "other-uid"

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, outside), storedConfig(t, allowed),
	)
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForReconciledConfig(t, dynamicClient, allowed)
	assertConfigNotReconciled(t, dynamicClient, outside)
	assertClusterWideConfigWatch(t, dynamicClient)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func waitForReconciledConfig(t *testing.T, client *dynamicfake.FakeDynamicClient, cfg *apply.OctobaConfig) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		reconciled, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
		if err == nil {
			condition, ok := ReadyCondition(reconciled)
			if ok && condition.Status == "True" && condition.Reason == ReasonReconciled {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("OctobaConfig %s/%s was not reconciled", cfg.Namespace, cfg.Name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertConfigNotReconciled(t *testing.T, client *dynamicfake.FakeDynamicClient, cfg *apply.OctobaConfig) {
	t.Helper()
	stored, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get OctobaConfig %s/%s: %v", cfg.Namespace, cfg.Name, err)
	}
	if condition, ok := ReadyCondition(stored); ok {
		t.Errorf("OctobaConfig %s/%s status = %+v, want no status", cfg.Namespace, cfg.Name, condition)
	}
}

func assertClusterWideConfigWatch(t *testing.T, client *dynamicfake.FakeDynamicClient) {
	t.Helper()
	var namespaces []string
	for _, action := range client.Actions() {
		if action.GetVerb() == "watch" && action.GetResource() == octobaConfigResource {
			namespaces = append(namespaces, action.GetNamespace())
		}
	}
	if len(namespaces) != 1 || namespaces[0] != "" {
		t.Errorf("OctobaConfig watch namespaces = %q, want one cluster-wide watch", namespaces)
	}
}

func storedConfig(t *testing.T, cfg *apply.OctobaConfig) *unstructured.Unstructured {
	t.Helper()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)
	return stored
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
