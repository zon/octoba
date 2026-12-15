package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestDeleteFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want deleteOptions
	}{
		{name: "defaults", want: deleteOptions{Timeout: apply.DefaultDeleteTimeout}},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--repo", "github.com/zon/octoba",
				"--config", "orders",
				"--timeout", "30s",
			},
			want: deleteOptions{
				Context: "kind-test",
				Repo:    "github.com/zon/octoba",
				Config:  "orders",
				Timeout: 30 * time.Second,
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

			if got := app.Delete.options(app.Context); got != tt.want {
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
	for _, flag := range []string{"--context", "--repo", "--config", "--timeout"} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("delete help does not list %q:\n%s", flag, stdout.String())
		}
	}
	for _, flag := range []string{"--nats-url"} {
		if strings.Contains(stdout.String(), flag) {
			t.Errorf("delete help lists removed flag %q:\n%s", flag, stdout.String())
		}
	}
}

func TestDeleteRejectsNATSURL(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"delete", "--nats-url", "nats://127.0.0.1:14222"}, &stdout, &stderr)

	if code == 0 {
		t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "--nats-url") {
		t.Errorf("error does not name --nats-url:\n%s", stderr.String())
	}
}

func TestDeleteRemovesOctobaConfigAndOpenCodeSecret(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\ntriggers:\n  orders.created:\n    command: [run]\n")

	identity, identityErr := repository.Resolve(".", "github.com/zon/orders")
	if identityErr != nil {
		t.Fatalf("resolve repository identity: %v", identityErr)
	}
	openCode := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      apply.RenderOpenCodeSecretName(identity.Identifier, "config"),
		Namespace: "orders",
	}}
	git := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: "orders"}}
	nats := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: "orders"}}
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"}}
	roleBinding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
		Name:      bootstrap.RoleBindingName,
		Namespace: "orders",
	}}
	client := fake.NewSimpleClientset(openCode, git, nats, source, roleBinding)
	dynamicClient := fakeApplyDynamicClient()
	createDeleteOctobaConfig(t, dynamicClient, identity.Identifier)
	workflow := createDeleteWorkflow(t, dynamicClient, identity.Identifier)

	options := deleteOptions{Repo: "github.com/zon/orders", Timeout: time.Second}

	if err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, root, options); err != nil {
		t.Fatalf("deleteRepositoryAtWith() error = %v", err)
	}
	if err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, root, options); err != nil {
		t.Fatalf("second deleteRepositoryAtWith() error = %v", err)
	}

	if _, err := dynamicClient.Resource(applyOctobaConfigResource).Namespace("orders").Get(
		context.Background(),
		identity.Identifier,
		metav1.GetOptions{},
	); !apierrors.IsNotFound(err) {
		t.Errorf("OctobaConfig still exists or get error = %v", err)
	}
	if _, err := client.CoreV1().Secrets("orders").Get(context.Background(), openCode.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("OpenCode Secret still exists or get error = %v", err)
	}
	for _, secret := range []*corev1.Secret{git, nats, source} {
		if _, err := client.CoreV1().Secrets(secret.Namespace).Get(context.Background(), secret.Name, metav1.GetOptions{}); err != nil {
			t.Errorf("shared Secret %q was deleted: %v", secret.Name, err)
		}
	}
	if _, err := client.RbacV1().RoleBindings("orders").Get(context.Background(), roleBinding.Name, metav1.GetOptions{}); err != nil {
		t.Errorf("chart RoleBinding was deleted: %v", err)
	}
	if _, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace("orders").Get(
		context.Background(),
		workflow.GetName(),
		metav1.GetOptions{},
	); err != nil {
		t.Errorf("created Workflow was deleted: %v", err)
	}
}

func TestDeleteRejectsUnknownConfig(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\ntriggers:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset()
	dynamicClient := fakeApplyDynamicClient()
	options := deleteOptions{Repo: "github.com/zon/orders", Config: "typo", Timeout: time.Second}

	err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, root, options)
	if err == nil {
		t.Fatal("deleteRepositoryAtWith() error = nil, want an unknown config error")
	}
	if !strings.Contains(err.Error(), `config "typo" not found`) {
		t.Errorf("error = %q, want it to contain %q", err.Error(), `config "typo" not found`)
	}
}

func TestDeleteTimesOutWaitingForFinalizer(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\ntriggers:\n  orders.created:\n    command: [run]\n")

	identity, identityErr := repository.Resolve(".", "github.com/zon/orders")
	if identityErr != nil {
		t.Fatalf("resolve repository identity: %v", identityErr)
	}
	client := fake.NewSimpleClientset()
	dynamicClient := fakeApplyDynamicClient()
	createDeleteOctobaConfig(t, dynamicClient, identity.Identifier)
	fakeDynamic, ok := dynamicClient.(*dynamicfake.FakeDynamicClient)
	if !ok {
		t.Fatalf("dynamic client = %T, want fake dynamic client", dynamicClient)
	}
	fakeDynamic.PrependReactor("delete", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, nil
	})
	options := deleteOptions{Repo: "github.com/zon/orders", Timeout: 10 * time.Millisecond}

	err := deleteRepositoryAtWith(context.Background(), client, dynamicClient, root, options)
	if err == nil {
		t.Fatal("deleteRepositoryAtWith() error = nil, want a finalizer timeout")
	}
	for _, part := range []string{"finalizer", identity.Identifier, "orders"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func createDeleteOctobaConfig(t *testing.T, dynamicClient dynamic.Interface, name string) {
	t.Helper()
	object := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": apply.OctobaConfigAPIVersion,
		"kind":       apply.OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":       name,
			"namespace":  "orders",
			"finalizers": []interface{}{apply.OctobaConfigFinalizer},
		},
	}}
	if _, err := dynamicClient.Resource(applyOctobaConfigResource).Namespace("orders").Create(
		context.Background(),
		object,
		metav1.CreateOptions{},
	); err != nil {
		t.Fatalf("create OctobaConfig: %v", err)
	}
}

func createDeleteWorkflow(t *testing.T, dynamicClient dynamic.Interface, identifier string) *unstructured.Unstructured {
	t.Helper()
	object := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": apply.WorkflowTemplateAPIVersion,
		"kind":       apply.WorkflowTemplateKind,
		"metadata": map[string]interface{}{
			"name":      "orders-created",
			"namespace": "orders",
			"labels": map[string]interface{}{
				apply.ManagedByLabel: "Octoba",
				apply.PartOfLabel:    identifier,
			},
		},
	}}
	created, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace("orders").Create(
		context.Background(),
		object,
		metav1.CreateOptions{},
	)
	if err != nil {
		t.Fatalf("create WorkflowTemplate: %v", err)
	}
	return created
}
