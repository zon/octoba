package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

var applyWorkflowTemplateResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "workflowtemplates",
}

var applyOctobaConfigResource = schema.GroupVersionResource{
	Group:    "octoba.io",
	Version:  "v1alpha1",
	Resource: "octobaconfigs",
}

var applyCustomResourceDefinitionResource = schema.GroupVersionResource{
	Group:    "apiextensions.k8s.io",
	Version:  "v1",
	Resource: "customresourcedefinitions",
}

func TestApplyFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want applyOptions
	}{
		{
			name: "no flags",
			want: applyOptions{Timeout: apply.DefaultApplyTimeout},
		},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--repo", "github.com/zon/octoba",
				"--git-private-key", "id_ed25519",
				"--git-known-hosts", "known_hosts",
				"--github-app-id", "123456",
				"--github-app-private-key", "app.pem",
				"--model-api-key", "anthropic=anthropic.key",
				"--model-api-key", "openai=openai.key",
				"--nats-url", "nats://127.0.0.1:14222",
				"--timeout", "30s",
			},
			want: applyOptions{
				Context:             "kind-test",
				Repo:                "github.com/zon/octoba",
				GitPrivateKey:       "id_ed25519",
				GitKnownHosts:       "known_hosts",
				GitHubAppID:         "123456",
				GitHubAppPrivateKey: "app.pem",
				ModelAPIKeys: map[string]string{
					"anthropic": "anthropic.key",
					"openai":    "openai.key",
				},
				NATSURL: "nats://127.0.0.1:14222",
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

			args := append([]string{"apply"}, tt.args...)
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}

			got := app.Apply.options(app.Context)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("options() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestApplyHelpShowsFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"apply", "--help"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	for _, flag := range []string{
		"--context",
		"--repo",
		"--git-private-key",
		"--git-known-hosts",
		"--github-app-id",
		"--github-app-private-key",
		"--model-api-key",
		"--nats-url",
		"--timeout",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("apply help does not list %q:\n%s", flag, stdout.String())
		}
	}
	for _, flag := range []string{
		"--image-repository",
		"--image-tag",
	} {
		if strings.Contains(stdout.String(), flag) {
			t.Errorf("apply help lists removed flag %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("apply help wrote to stderr:\n%s", stderr.String())
	}
}

func TestApplyRejectsRemovedImageFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		flag string
	}{
		{
			name: "image repository",
			args: []string{"--image-repository", "ghcr.io/zon/octoba"},
			flag: "--image-repository",
		},
		{
			name: "image tag",
			args: []string{"--image-tag", "1.0.0"},
			flag: "--image-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append([]string{"apply"}, tt.args...), &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.flag) {
				t.Errorf("error does not name %q:\n%s", tt.flag, stderr.String())
			}
		})
	}
}

func TestApplyWritesOctobaConfigWithoutGeneratedResources(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return nil, os.ErrInvalid
	}
	options := applyOptions{Repo: "github.com/zon/orders"}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	configs, err := dynamicClient.Resource(applyOctobaConfigResource).Namespace("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list OctobaConfigs in orders: %v", err)
	}
	if len(configs.Items) != 1 {
		t.Fatalf("OctobaConfigs in orders = %d, want 1", len(configs.Items))
	}
	data, err := json.Marshal(configs.Items[0].Object)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	var cfg apply.OctobaConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("decode OctobaConfig: %v", err)
	}
	if got := cfg.Labels[apply.ManagedByLabel]; got != "Octoba" {
		t.Errorf("managed-by label = %q, want Octoba", got)
	}
	if got := cfg.Annotations[apply.RepositoryAnnotation]; got != "github.com/zon/orders" {
		t.Errorf("repository annotation = %q, want github.com/zon/orders", got)
	}
	if len(cfg.Spec.Workflows) != 1 || cfg.Spec.Workflows[0].Subjects[0] != "orders.created" {
		t.Errorf("workflows = %+v, want the converted orders.created workflow", cfg.Spec.Workflows)
	}

	configMaps, err := client.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list ConfigMaps in orders: %v", err)
	}
	if len(configMaps.Items) != 0 {
		t.Errorf("ConfigMaps in orders = %+v, want none", configMaps.Items)
	}
	templates, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list WorkflowTemplates in orders: %v", err)
	}
	if len(templates.Items) != 0 {
		t.Errorf("WorkflowTemplates in orders = %d, want none", len(templates.Items))
	}
}

func TestApplyDoesNotConnectToNATS(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	connected := false
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		connected = true
		return nil, os.ErrInvalid
	}
	options := applyOptions{
		Repo:    "github.com/zon/orders",
		NATSURL: "nats://127.0.0.1:14222",
	}

	if err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options); err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}
	if connected {
		t.Error("apply connected to NATS, want no connection")
	}
}

func hasEnv(container *corev1.Container, name, value string) bool {
	for _, env := range container.Env {
		if env.Name == name {
			return env.Value == value
		}
	}
	return false
}

func TestApplyFailsWhenRepoNamespaceLacksNATSSecret(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"), applyNATSSecret("octoba"))
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, applyOptions{Repo: "github.com/zon/orders"})

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing Secret error")
	}
	for _, part := range []string{"orders", apply.NATSSecretName} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyFailsWhenRepoNamespaceLacksGitSecret(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, applyOptions{Repo: "github.com/zon/orders"})

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing git Secret error")
	}
	for _, part := range []string{"orders", apply.GitSecretName, "--git-private-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyCreatesGitSecretFromFiles(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, "id_ed25519", "private-key")
	writeApplyFile(t, root, "known_hosts", "known-hosts")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo:          "github.com/zon/orders",
		GitPrivateKey: filepath.Join(root, "id_ed25519"),
		GitKnownHosts: filepath.Join(root, "known_hosts"),
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.GitSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get git Secret: %v", err)
	}
	if secret.Type != corev1.SecretTypeSSHAuth {
		t.Errorf("git Secret type = %q, want %q", secret.Type, corev1.SecretTypeSSHAuth)
	}
	if got := string(secret.Data[apply.GitPrivateKey]); got != "private-key" {
		t.Errorf("git Secret %q = %q, want private-key", apply.GitPrivateKey, got)
	}
	if got := string(secret.Data[apply.GitKnownHosts]); got != "known-hosts" {
		t.Errorf("git Secret %q = %q, want known-hosts", apply.GitKnownHosts, got)
	}
}

func TestApplyFillsGitSecretFromPrivateKey(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, "id_ed25519", "private-key")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: "orders"},
			Data:       map[string][]byte{"extra": []byte("keep")},
		},
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo:          "github.com/zon/orders",
		GitPrivateKey: filepath.Join(root, "id_ed25519"),
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.GitSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get git Secret: %v", err)
	}
	if secret.Type != corev1.SecretTypeSSHAuth {
		t.Errorf("git Secret type = %q, want %q", secret.Type, corev1.SecretTypeSSHAuth)
	}
	if got := string(secret.Data[apply.GitPrivateKey]); got != "private-key" {
		t.Errorf("git Secret %q = %q, want private-key", apply.GitPrivateKey, got)
	}
	if got := string(secret.Data["extra"]); got != "keep" {
		t.Errorf("git Secret extra data = %q, want keep", got)
	}
}

func TestApplyCreatesGitHubAppSecretFromFiles(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: https://github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, "app.pem", "private-key")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo:                "github.com/zon/orders",
		GitHubAppID:         "123456",
		GitHubAppPrivateKey: filepath.Join(root, "app.pem"),
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.GitSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get git Secret: %v", err)
	}
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("git Secret type = %q, want %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[apply.GitHubAppID]); got != "123456" {
		t.Errorf("git Secret %q = %q, want 123456", apply.GitHubAppID, got)
	}
	if got := string(secret.Data[apply.GitHubAppPrivateKey]); got != "private-key" {
		t.Errorf("git Secret %q = %q, want private-key", apply.GitHubAppPrivateKey, got)
	}
}

func TestApplyFailsWhenGitHubAppCredentialsAreMissing(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: https://github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, applyOptions{Repo: "github.com/zon/orders"})

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want missing GitHub App credentials")
	}
	for _, part := range []string{"orders", apply.GitSecretName, apply.GitHubAppID, "--github-app-id"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyRejectsUnreadableGitHubAppPrivateKey(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: https://github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	keyPath := filepath.Join(root, "missing-app.pem")
	options := applyOptions{
		Repo:                "github.com/zon/orders",
		GitHubAppID:         "123456",
		GitHubAppPrivateKey: keyPath,
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing private key file error")
	}
	for _, part := range []string{"--github-app-private-key", keyPath} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyKeepsCompleteGitSecret(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, "id_ed25519", "new-key")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: "orders"},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{apply.GitPrivateKey: []byte("existing-key")},
		},
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo:          "github.com/zon/orders",
		GitPrivateKey: filepath.Join(root, "id_ed25519"),
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), apply.GitSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get git Secret: %v", err)
	}
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("git Secret type = %q, want unchanged %q", secret.Type, corev1.SecretTypeOpaque)
	}
	if got := string(secret.Data[apply.GitPrivateKey]); got != "existing-key" {
		t.Errorf("git Secret %q = %q, want existing-key", apply.GitPrivateKey, got)
	}
}

func TestApplyRejectsUnreadableGitPrivateKey(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	keyPath := filepath.Join(root, "missing-key")
	options := applyOptions{Repo: "github.com/zon/orders", GitPrivateKey: keyPath}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing private key file error")
	}
	for _, part := range []string{"--git-private-key", keyPath} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyReadsModelAPIKeyFromFile(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nmodel: anthropic/claude-sonnet-5-5\nworkflows:\n  orders.created:\n    prompt: review the order\n")
	writeApplyFile(t, root, "anthropic.key", "key-from-file")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo: "github.com/zon/orders",
		ModelAPIKeys: map[string]string{
			"anthropic": filepath.Join(root, "anthropic.key"),
		},
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}
}

func TestApplyFailsWithoutModelAPIKey(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nmodel: anthropic/claude-sonnet-5-5\nworkflows:\n  orders.created:\n    prompt: review the order\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, applyOptions{Repo: "github.com/zon/orders"})

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing key error")
	}
	for _, part := range []string{"anthropic", "--model-api-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyRejectsUnreadableModelAPIKey(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nmodel: anthropic/claude-sonnet-5-5\nworkflows:\n  orders.created:\n    prompt: review the order\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	keyPath := filepath.Join(root, "missing.key")
	options := applyOptions{
		Repo: "github.com/zon/orders",
		ModelAPIKeys: map[string]string{
			"anthropic": keyPath,
		},
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing key file error")
	}
	for _, part := range []string{"--model-api-key", "anthropic", keyPath} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyMissingClusterConfig(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    command: [run]\n")
	client := fake.NewSimpleClientset()
	options := applyOptions{}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAt() error = nil, want an error")
	}
	for _, part := range []string{"cluster config", "octoba"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
}

func TestApplyInvalidConfigChangesNothing(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    args: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"))
	options := applyOptions{}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAt() error = nil, want an error")
	}
	for _, part := range []string{".octoba/config.yaml", "workflows.orders.created.command"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)

	configMap, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	if configMap.Data[bootstrap.ConfigMapKey] != applyClusterConfigData {
		t.Errorf("cluster ConfigMap changed: %v", configMap.Data)
	}
}

func TestApplyInvalidClusterConfigChangesNothing(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: "octoba"},
		Data:       map[string]string{bootstrap.ConfigMapKey: "nats: [unclosed\n"},
	})
	options := applyOptions{}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAt() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "octoba") {
		t.Errorf("error = %q, want it to name the namespace", err)
	}
	assertNoApplyMutations(t, client)
}

func TestApplyRejectsNamespaceOutsideRepoNamespaces(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")

	cluster := applyClusterConfigMap("octoba")
	cluster.Data[bootstrap.ConfigMapKey] = strings.Replace(applyClusterConfigData, "  - orders", "  - billing", 1)
	client := fake.NewSimpleClientset(cluster)
	dynamicClient := fakeApplyDynamicClient()

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, bootstrap.Connect, root, applyOptions{Repo: "github.com/zon/orders"})
	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a disallowed namespace error")
	}
	for _, part := range []string{"orders", "repoNamespaces"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
	assertNoApplyOctobaConfigs(t, dynamicClient, "orders")
}

func TestApplyRejectsMissingOctobaConfigCRD(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/config.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nrepos:\n  - uri: github.com/zon/octoba\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(
		applyClusterConfigMap("octoba"),
		applyNATSSecret("octoba"),
		applyRepoNATSSecret("orders"),
	)
	dynamicClient := fakeApplyDynamicClientWithoutCRD()

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, bootstrap.Connect, root, applyOptions{Repo: "github.com/zon/orders"})
	if err == nil {
		t.Fatal("applyRepositoryAtWith() error = nil, want a missing CRD error")
	}
	for _, part := range []string{"OctobaConfig", "CRD", apply.OctobaConfigCRDName} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoApplyMutations(t, client)
	assertNoApplyOctobaConfigs(t, dynamicClient, "orders")
}

func assertNoApplyOctobaConfigs(t *testing.T, dynamicClient dynamic.Interface, namespace string) {
	t.Helper()

	configs, err := dynamicClient.Resource(applyOctobaConfigResource).Namespace(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list OctobaConfigs in %s: %v", namespace, err)
	}
	if len(configs.Items) != 0 {
		t.Errorf("OctobaConfigs in %s = %d, want none", namespace, len(configs.Items))
	}
}

const applyClusterConfigData = `
repoNamespaces:
  - orders
nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: token
  tls: false
  stream: octoba
limits:
  natsPayload: 1Mi
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 168h
`

func applyClusterConfigMap(namespace string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: namespace},
		Data:       map[string]string{bootstrap.ConfigMapKey: applyClusterConfigData},
	}
}

func applyNATSSecret(namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: namespace},
		Data:       map[string][]byte{"token": []byte("secret")},
	}
}

func applyRepoNATSSecret(namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: namespace},
		Data:       map[string][]byte{"token": []byte("secret")},
	}
}

func fakeApplyDynamicClient() dynamic.Interface {
	return fakeApplyDynamicClientWithCRD(true)
}

func fakeApplyDynamicClientWithoutCRD() dynamic.Interface {
	return fakeApplyDynamicClientWithCRD(false)
}

func fakeApplyDynamicClientWithCRD(installed bool) dynamic.Interface {
	scheme := runtime.NewScheme()
	addApplyFakeType(scheme, applyCustomResourceDefinitionResource.GroupVersion(), "CustomResourceDefinition")
	addApplyFakeType(scheme, applyOctobaConfigResource.GroupVersion(), "OctobaConfig")
	addApplyFakeType(scheme, applyWorkflowTemplateResource.GroupVersion(), "WorkflowTemplate")

	objects := []runtime.Object{}
	if installed {
		objects = append(objects, &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": applyCustomResourceDefinitionResource.GroupVersion().String(),
			"kind":       "CustomResourceDefinition",
			"metadata":   map[string]interface{}{"name": apply.OctobaConfigCRDName},
		}})
	}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		scheme,
		map[schema.GroupVersionResource]string{
			applyWorkflowTemplateResource: "WorkflowTemplateList",
			applyOctobaConfigResource:     "OctobaConfigList",
		},
		objects...,
	)
	client.PrependReactor("create", "octobaconfigs", markApplyConfigReady)
	client.PrependReactor("update", "octobaconfigs", markApplyConfigReady)
	return client
}

func addApplyFakeType(scheme *runtime.Scheme, groupVersion schema.GroupVersion, kind string) {
	scheme.AddKnownTypeWithName(groupVersion.WithKind(kind), &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(groupVersion.WithKind(kind+"List"), &unstructured.UnstructuredList{})
}

func markApplyConfigReady(action ktesting.Action) (bool, runtime.Object, error) {
	objectAction, ok := action.(interface{ GetObject() runtime.Object })
	if !ok {
		return false, nil, nil
	}
	object, ok := objectAction.GetObject().(*unstructured.Unstructured)
	if !ok {
		return false, nil, nil
	}
	object.SetGeneration(1)
	object.Object["status"] = map[string]interface{}{
		"observedGeneration": int64(1),
		"conditions": []interface{}{
			map[string]interface{}{
				"type":   "Ready",
				"status": "True",
				"reason": "Reconciled",
			},
		},
	}
	return false, nil, nil
}

type fakeApplyStream struct {
	config  nats.StreamConfig
	created time.Time
	lastSeq uint64
}

func (f *fakeApplyStream) ServerVersion() string {
	return "2.10.0"
}

func (f *fakeApplyStream) StreamInfo(name string) (*nats.StreamInfo, error) {
	created := f.created
	if created.IsZero() {
		created = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	}
	return &nats.StreamInfo{
		Config:  f.config,
		Created: created,
		State:   nats.StreamState{LastSeq: f.lastSeq},
	}, nil
}

func (f *fakeApplyStream) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	f.config = *config
	return f.StreamInfo(config.Name)
}

func (f *fakeApplyStream) Close() {}

func writeApplyFile(t *testing.T, root, name, contents string) {
	t.Helper()

	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}

func assertNoApplyMutations(t *testing.T, client *fake.Clientset) {
	t.Helper()

	for _, action := range client.Actions() {
		switch action.GetVerb() {
		case "create", "update", "patch", "delete", "deletecollection":
			t.Errorf("apply performed %s on %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
}
