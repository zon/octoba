package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

var applyWorkflowTemplateResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "workflowtemplates",
}

func TestApplyFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want applyOptions
	}{
		{
			name: "required flags",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			want: applyOptions{
				ImageRepository: "ghcr.io/zon/octoba",
				ImageTag:        "1.0.0",
			},
		},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--repo", "github.com/zon/octoba",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "2.0.0",
			},
			want: applyOptions{
				Context:         "kind-test",
				Repo:            "github.com/zon/octoba",
				ImageRepository: "ghcr.io/zon/octoba",
				ImageTag:        "2.0.0",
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

			got, err := app.Apply.options()
			if err != nil {
				t.Fatalf("options() error = %v", err)
			}
			if got != tt.want {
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
		"--image-repository",
		"--image-tag",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("apply help does not list %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("apply help wrote to stderr:\n%s", stderr.String())
	}
}

func TestApplyFlagErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		flag string
	}{
		{
			name: "missing image repository",
			args: []string{"--image-tag", "1.0.0"},
			flag: "--image-repository",
		},
		{
			name: "missing image tag",
			args: []string{"--image-repository", "ghcr.io/zon/octoba"},
			flag: "--image-tag",
		},
		{
			name: "blank image repository",
			args: []string{"--image-repository=", "--image-tag", "1.0.0"},
			flag: "--image-repository",
		},
		{
			name: "blank image tag",
			args: []string{"--image-repository", "ghcr.io/zon/octoba", "--image-tag="},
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

func TestApplyMissingImageFlagChangesNothing(t *testing.T) {
	tests := []struct {
		name    string
		options applyOptions
		flag    string
	}{
		{
			name:    "missing repository",
			options: applyOptions{ImageTag: "1.0.0"},
			flag:    "--image-repository",
		},
		{
			name:    "missing tag",
			options: applyOptions{ImageRepository: "ghcr.io/zon/octoba"},
			flag:    "--image-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command := ApplyCmd{
				Context:         tt.options.Context,
				Repo:            tt.options.Repo,
				ImageRepository: tt.options.ImageRepository,
				ImageTag:        tt.options.ImageTag,
			}

			_, err := command.options()

			if err == nil || !strings.Contains(err.Error(), tt.flag) {
				t.Fatalf("options() error = %v, want it to name %q", err, tt.flag)
			}
		})
	}
}

func TestApplyReadsConfigSetAndClusterConfig(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, ".octoba/billing.yaml", "namespace: billing\nimage:\n  repository: ghcr.io/zon/work\nworkflows:\n  billing.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"), applyNATSSecret("octoba"))
	dynamicClient := fakeApplyDynamicClient()
	stream := &fakeApplyStream{config: nats.StreamConfig{Name: "octoba"}}
	connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
	options := applyOptions{
		Repo:            "github.com/zon/orders",
		ImageRepository: "ghcr.io/zon/octoba",
		ImageTag:        "1.0.0",
	}

	err := applyRepositoryAtWith(context.Background(), client, dynamicClient, connect, root, options)
	if err != nil {
		t.Fatalf("applyRepositoryAtWith() error = %v", err)
	}

	dispatchers := 0
	configMaps, err := client.CoreV1().ConfigMaps("octoba").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list Octoba ConfigMaps: %v", err)
	}
	for _, configMap := range configMaps.Items {
		if configMap.Labels[apply.ComponentLabel] == apply.DispatcherComponent {
			dispatchers++
		}
	}
	if dispatchers != 2 {
		t.Errorf("dispatcher ConfigMaps = %d, want 2", dispatchers)
	}

	for _, namespace := range []string{"orders", "billing"} {
		workConfigMaps := 0
		configMaps, err := client.CoreV1().ConfigMaps(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list ConfigMaps in %q: %v", namespace, err)
		}
		for _, configMap := range configMaps.Items {
			if configMap.Labels[apply.ComponentLabel] == apply.WorkComponent {
				workConfigMaps++
			}
		}
		if workConfigMaps != 1 {
			t.Errorf("work ConfigMaps in %q = %d, want 1", namespace, workConfigMaps)
		}

		roleBindings, err := client.RbacV1().RoleBindings(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list RoleBindings in %q: %v", namespace, err)
		}
		if len(roleBindings.Items) != 1 {
			t.Errorf("RoleBindings in %q = %d, want 1", namespace, len(roleBindings.Items))
		}

		secrets, err := client.CoreV1().Secrets(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list Secrets in %q: %v", namespace, err)
		}
		if len(secrets.Items) != 1 {
			t.Errorf("Secrets in %q = %d, want 1", namespace, len(secrets.Items))
		}

		templates, err := dynamicClient.Resource(applyWorkflowTemplateResource).Namespace(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list WorkflowTemplates in %q: %v", namespace, err)
		}
		if len(templates.Items) != 1 {
			t.Errorf("WorkflowTemplates in %q = %d, want 1", namespace, len(templates.Items))
		}
	}
}

func TestApplyMissingClusterConfig(t *testing.T) {
	root := t.TempDir()
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    command: [run]\n")
	client := fake.NewSimpleClientset()
	options := applyOptions{ImageRepository: "ghcr.io/zon/octoba", ImageTag: "1.0.0"}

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
	writeApplyFile(t, root, ".octoba/broken.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    args: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"))
	options := applyOptions{ImageRepository: "ghcr.io/zon/octoba", ImageTag: "1.0.0"}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAt() error = nil, want an error")
	}
	for _, part := range []string{".octoba/broken.yaml", "workflows.orders.created.command"} {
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
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: "octoba"},
		Data:       map[string]string{bootstrap.ConfigMapKey: "nats: [unclosed\n"},
	})
	options := applyOptions{ImageRepository: "ghcr.io/zon/octoba", ImageTag: "1.0.0"}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil {
		t.Fatal("applyRepositoryAt() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "octoba") {
		t.Errorf("error = %q, want it to name the namespace", err)
	}
	assertNoApplyMutations(t, client)
}

const applyClusterConfigData = `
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

func fakeApplyDynamicClient() dynamic.Interface {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			applyWorkflowTemplateResource: "WorkflowTemplateList",
		},
	)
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
