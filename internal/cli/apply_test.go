package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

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
	writeApplyFile(t, root, ".octoba/orders.yaml", "namespace: orders\nworkflows:\n  orders.created:\n    command: [run]\n")
	writeApplyFile(t, root, ".octoba/billing.yaml", "namespace: billing\nworkflows:\n  billing.created:\n    command: [run]\n")

	client := fake.NewSimpleClientset(applyClusterConfigMap("octoba"))
	options := applyOptions{ImageRepository: "ghcr.io/zon/octoba", ImageTag: "1.0.0"}

	err := applyRepositoryAt(context.Background(), client, root, options)

	if err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("applyRepositoryAt() error = %v, want the apply executor to be pending", err)
	}
	assertNoApplyMutations(t, client)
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
