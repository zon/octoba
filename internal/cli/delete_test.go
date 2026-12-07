package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDeleteFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want deleteOptions
	}{
		{name: "defaults"},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--repo", "github.com/zon/octoba",
				"--config", "orders",
				"--nats-url", "nats://127.0.0.1:14222",
			},
			want: deleteOptions{
				Context: "kind-test",
				Repo:    "github.com/zon/octoba",
				Config:  "orders",
				NATSURL: "nats://127.0.0.1:14222",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var app App
			parser, err := kong.New(&app, kong.Name("octoba"), kong.Exit(func(int) {}))
			if err != nil {
				t.Fatalf("kong.New() error = %v", err)
			}
			args := append([]string{"delete"}, tt.args...)
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}

			got := deleteOptions{
				Context: app.Context,
				Repo:    app.Delete.Repo,
				Config:  app.Delete.Config,
				NATSURL: app.Delete.NATSURL,
			}
			if got != tt.want {
				t.Errorf("delete options = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDeleteHelpShowsFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"delete", "--help"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	for _, flag := range []string{"--context", "--repo", "--config", "--nats-url"} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("delete help does not list %q:\n%s", flag, stdout.String())
		}
	}
}

func TestDeleteRemovesRepositoryResources(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, ".octoba/billing.yaml", "namespace: billing\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  billing.created:\n    command: [run]\n")

	identity, identityErr := repository.Resolve(".", "github.com/zon/orders")
	if identityErr != nil {
		t.Fatalf("resolve repository identity: %v", identityErr)
	}
	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"), applyNATSSecret("octoba"))
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeDeleteStream{config: nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.created"}}}
	seedDeleteResources(t, client, dynamicClient, identity)
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := deleteOptions{Repo: "github.com/zon/orders"}

	if err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options); err != nil {
		t.Fatalf("deleteRepositoryAtWith() error = %v", err)
	}
	if err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options); err != nil {
		t.Fatalf("second deleteRepositoryAtWith() error = %v", err)
	}

	for _, namespace := range []string{"octoba", "orders", "billing"} {
		assertDeleteConfigMaps(t, client, namespace, identity, "")
	}
	if _, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), "shared", metav1.GetOptions{}); err != nil {
		t.Errorf("shared ConfigMap was deleted: %v", err)
	}
	if _, err := client.CoreV1().Secrets("octoba").Get(context.Background(), "nats", metav1.GetOptions{}); err != nil {
		t.Errorf("source Secret was deleted: %v", err)
	}
	if _, err := client.RbacV1().RoleBindings("orders").Get(context.Background(), bootstrap.RoleBindingName, metav1.GetOptions{}); err != nil {
		t.Errorf("dispatcher RoleBinding was deleted: %v", err)
	}
	if _, err := client.RbacV1().RoleBindings("orders").Get(context.Background(), bootstrap.WorkflowClusterRoleName, metav1.GetOptions{}); err != nil {
		t.Errorf("workflow RoleBinding was deleted: %v", err)
	}
	if _, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.NATSSecretName, metav1.GetOptions{}); err != nil {
		t.Errorf("repo NATS Secret was deleted: %v", err)
	}
	for _, namespace := range []string{"orders", "billing"} {
		if _, err := client.CoreV1().Secrets(namespace).Get(context.Background(), apply.GitSecretName, metav1.GetOptions{}); err != nil {
			t.Errorf("git Secret in %q was deleted: %v", namespace, err)
		}
		templates, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list WorkflowTemplates in %q: %v", namespace, err)
		}
		if len(templates.Items) != 0 {
			t.Errorf("WorkflowTemplates in %q = %d, want 0", namespace, len(templates.Items))
		}
	}
	if len(stream.updates) != 0 {
		t.Errorf("delete updated the stream: %v", stream.updates)
	}
	if !equalStrings(stream.config.Subjects, []string{"orders.created"}) {
		t.Errorf("stream subjects = %v, want unchanged", stream.config.Subjects)
	}
	if len(stream.deleted) != 4 {
		t.Errorf("deleted consumers = %v, want one per config and run", stream.deleted)
	}
}

func TestDeleteNATSURLOverridesConnection(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"), applyNATSSecret("octoba"))
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeDeleteStream{config: nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.created"}}}
	var connected string
	connect := func(connection bootstrap.Connection, _ *corev1.Secret) (bootstrap.NATSClient, error) {
		connected = connection.URL
		return stream, nil
	}
	options := deleteOptions{Repo: "github.com/zon/orders", NATSURL: "nats://127.0.0.1:14222"}

	if err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options); err != nil {
		t.Fatalf("deleteRepositoryAtWith() error = %v", err)
	}
	if connected != options.NATSURL {
		t.Errorf("connected to %q, want %q", connected, options.NATSURL)
	}
}

func TestDeleteOneConfigKeepsTheOther(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, ".octoba/billing.yaml", "namespace: billing\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  billing.created:\n    command: [run]\n")

	identity, identityErr := repository.Resolve(".", "github.com/zon/orders")
	if identityErr != nil {
		t.Fatalf("resolve repository identity: %v", identityErr)
	}
	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"), applyNATSSecret("octoba"))
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeDeleteStream{config: nats.StreamConfig{Name: "octoba"}}
	seedDeleteResources(t, client, dynamicClient, identity)
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}

	err := deleteRepositoryAtWith(
		context.Background(),
		client,
		dynamicClient,
		connect,
		root,
		deleteOptions{Repo: "github.com/zon/orders", Config: "orders"},
	)
	if err != nil {
		t.Fatalf("deleteRepositoryAtWith() error = %v", err)
	}

	if _, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), apply.RenderDispatcherConfigMapName(identity.Identifier, "orders"), metav1.GetOptions{}); err == nil {
		t.Error("orders dispatcher ConfigMap still exists")
	}
	if _, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), apply.RenderDispatcherConfigMapName(identity.Identifier, "billing"), metav1.GetOptions{}); err != nil {
		t.Errorf("billing dispatcher ConfigMap was deleted: %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps("billing").Get(context.Background(), "billing-created-work", metav1.GetOptions{}); err != nil {
		t.Errorf("billing work ConfigMap was deleted: %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps("orders").Get(context.Background(), "orders-created-work", metav1.GetOptions{}); err == nil {
		t.Error("orders work ConfigMap still exists")
	}
	if _, err := client.RbacV1().RoleBindings("orders").Get(context.Background(), bootstrap.RoleBindingName, metav1.GetOptions{}); err != nil {
		t.Errorf("orders dispatcher RoleBinding was deleted: %v", err)
	}
	if _, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.NATSSecretName, metav1.GetOptions{}); err != nil {
		t.Errorf("orders repo NATS Secret was deleted: %v", err)
	}
	if _, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.GitSecretName, metav1.GetOptions{}); err != nil {
		t.Errorf("orders git Secret was deleted: %v", err)
	}
	templates, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace("billing").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list billing WorkflowTemplates: %v", err)
	}
	if len(templates.Items) != 1 {
		t.Errorf("billing WorkflowTemplates = %d, want 1", len(templates.Items))
	}
	if len(stream.deleted) != 1 || !strings.Contains(stream.deleted[0], apply.RenderConsumerName(identity.Identifier, "orders")) {
		t.Errorf("deleted consumers = %v, want only the orders consumer", stream.deleted)
	}
}

func seedDeleteResources(t *testing.T, client *fake.Clientset, dynamicClient dynamic.Interface, identity repository.Identity) {
	t.Helper()
	ctx := context.Background()

	shared := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name:      "shared",
		Namespace: "octoba",
		Labels:    map[string]string{apply.ComponentLabel: "common"},
	}}
	if _, err := client.CoreV1().ConfigMaps("octoba").Create(ctx, shared, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create shared ConfigMap: %v", err)
	}

	for _, cfg := range []struct {
		name      string
		namespace string
	}{
		{name: "orders", namespace: "orders"},
		{name: "billing", namespace: "billing"},
	} {
		labels := apply.ResourceLabels(identity, cfg.name)
		dispatcherLabels := copyLabels(labels)
		dispatcherLabels[apply.ComponentLabel] = apply.DispatcherComponent
		dispatcher := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      apply.RenderDispatcherConfigMapName(identity.Identifier, cfg.name),
			Namespace: "octoba",
			Labels:    dispatcherLabels,
		}}
		state := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      apply.RenderStateConfigMapName(identity.Identifier, cfg.name),
			Namespace: "octoba",
			Labels: map[string]string{
				apply.ManagedByLabel: "Octoba",
				apply.ComponentLabel: apply.StateComponent,
				apply.InstanceLabel:  cfg.name,
			},
			Annotations: map[string]string{apply.RepositoryAnnotation: identity.Annotation},
		}}
		workLabels := copyLabels(labels)
		workLabels[apply.ComponentLabel] = apply.WorkComponent
		work := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Name:      cfg.name + "-created-work",
			Namespace: cfg.namespace,
			Labels:    workLabels,
		}}
		for _, configMap := range []*corev1.ConfigMap{dispatcher, state, work} {
			if _, err := client.CoreV1().ConfigMaps(configMap.Namespace).Create(ctx, configMap, metav1.CreateOptions{}); err != nil {
				t.Fatalf("create ConfigMap %q: %v", configMap.Name, err)
			}
		}

		roleBinding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.RoleBindingName,
			Namespace: cfg.namespace,
			Labels:    chartAccessLabels(),
		}}
		if _, err := client.RbacV1().RoleBindings(cfg.namespace).Create(ctx, roleBinding, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create RoleBinding: %v", err)
		}
		executorRoleBinding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.WorkflowClusterRoleName,
			Namespace: cfg.namespace,
			Labels:    chartAccessLabels(),
		}}
		if _, err := client.RbacV1().RoleBindings(cfg.namespace).Create(ctx, executorRoleBinding, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create workflow RoleBinding: %v", err)
		}

		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name:      apply.NATSSecretName,
			Namespace: cfg.namespace,
			Labels:    chartAccessLabels(),
		}}
		if _, err := client.CoreV1().Secrets(cfg.namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create repo NATS Secret: %v", err)
		}

		gitSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      apply.GitSecretName,
				Namespace: cfg.namespace,
				Labels:    labels,
			},
			Type: corev1.SecretTypeSSHAuth,
			Data: map[string][]byte{apply.GitPrivateKey: []byte("key")},
		}
		if _, err := client.CoreV1().Secrets(cfg.namespace).Create(ctx, gitSecret, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create git Secret: %v", err)
		}

		template := &apply.WorkflowTemplate{
			TypeMeta: metav1.TypeMeta{
				APIVersion: apply.WorkflowTemplateAPIVersion,
				Kind:       apply.WorkflowTemplateKind,
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      cfg.name + "-created",
				Namespace: cfg.namespace,
				Labels:    labels,
			},
		}
		object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(template)
		if err != nil {
			t.Fatalf("encode WorkflowTemplate: %v", err)
		}
		unstructuredTemplate := &unstructured.Unstructured{Object: object}
		unstructuredTemplate.SetAPIVersion(apply.WorkflowTemplateAPIVersion)
		unstructuredTemplate.SetKind(apply.WorkflowTemplateKind)
		if _, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace(cfg.namespace).Create(ctx, unstructuredTemplate, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create WorkflowTemplate: %v", err)
		}
	}
}

func assertDeleteConfigMaps(t *testing.T, client *fake.Clientset, namespace string, identity repository.Identity, configName string) {
	t.Helper()
	configMaps, err := client.CoreV1().ConfigMaps(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list ConfigMaps in %q: %v", namespace, err)
	}
	for _, configMap := range configMaps.Items {
		if configMap.Labels[apply.ManagedByLabel] != "Octoba" ||
			configMap.Labels[apply.PartOfLabel] != identity.Identifier {
			continue
		}
		if configName != "" && configMap.Labels[apply.InstanceLabel] != configName {
			continue
		}
		t.Errorf("managed ConfigMap %q still exists in namespace %q", configMap.Name, namespace)
	}
	for _, name := range []string{
		apply.RenderStateConfigMapName(identity.Identifier, "orders"),
		apply.RenderStateConfigMapName(identity.Identifier, "billing"),
	} {
		if _, err := client.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{}); err == nil {
			t.Errorf("state ConfigMap %q still exists in namespace %q", name, namespace)
		}
	}
}

func chartAccessLabels() map[string]string {
	return map[string]string{
		apply.ManagedByLabel:     "Helm",
		"app.kubernetes.io/name": "octoba",
		apply.ComponentLabel:     "common",
	}
}

func copyLabels(labels map[string]string) map[string]string {
	copied := make(map[string]string, len(labels))
	for key, value := range labels {
		copied[key] = value
	}
	return copied
}

type fakeDeleteStream struct {
	config  nats.StreamConfig
	deleted []string
	updates []nats.StreamConfig
}

func (f *fakeDeleteStream) ServerVersion() string { return "2.10.0" }

func (f *fakeDeleteStream) StreamInfo(string) (*nats.StreamInfo, error) {
	return &nats.StreamInfo{Config: f.config}, nil
}

func (f *fakeDeleteStream) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	f.config = *config
	f.updates = append(f.updates, *config)
	return f.StreamInfo(config.Name)
}

func (f *fakeDeleteStream) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	f.deleted = append(f.deleted, stream+"/"+consumer)
	return nil
}

func (f *fakeDeleteStream) Close() {}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
