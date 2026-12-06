package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

const hookTestConfig = `tls:
  secret: hook-tls
repos:
  - uri: https://github.com/zon/octoba.git
    secret: octoba-hook
    events: [Push]
  - uri: https://github.com/zon/nested/repo
    secret: nested-hook
    events: [Issues]
`

func TestWebhooksFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want webhooksOptions
	}{
		{
			name: "defaults",
			args: []string{
				"hooks.yaml",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			want: webhooksOptions{
				Config:          "hooks.yaml",
				Namespace:       "octoba",
				ImageRepository: "ghcr.io/zon/octoba",
				ImageTag:        "1.0.0",
			},
		},
		{
			name: "every flag",
			args: []string{
				"hooks.yaml",
				"--context", "kind-test",
				"--namespace", "flows",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "2.0.0",
			},
			want: webhooksOptions{
				Config:          "hooks.yaml",
				Context:         "kind-test",
				Namespace:       "flows",
				ImageRepository: "ghcr.io/zon/octoba",
				ImageTag:        "2.0.0",
			},
		},
		{
			name: "short namespace flag",
			args: []string{
				"hooks.yaml",
				"-n", "flows",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			want: webhooksOptions{
				Config:          "hooks.yaml",
				Namespace:       "flows",
				ImageRepository: "ghcr.io/zon/octoba",
				ImageTag:        "1.0.0",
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

			args := append([]string{"webhooks"}, tt.args...)
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}

			got, err := app.Webhooks.options(app.Context)
			if err != nil {
				t.Fatalf("options() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("options() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWebhooksHelpShowsFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"webhooks", "--help"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	for _, flag := range []string{
		"--context",
		"--namespace",
		"--image-repository",
		"--image-tag",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("webhooks help does not list %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("webhooks help wrote to stderr:\n%s", stderr.String())
	}
}

func TestWebhooksFlagErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing config",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			want: "config",
		},
		{
			name: "missing image repository",
			args: []string{
				"hooks.yaml",
				"--image-tag", "1.0.0",
			},
			want: "--image-repository",
		},
		{
			name: "missing image tag",
			args: []string{
				"hooks.yaml",
				"--image-repository", "ghcr.io/zon/octoba",
			},
			want: "--image-tag",
		},
		{
			name: "blank image repository",
			args: []string{
				"hooks.yaml",
				"--image-repository=",
				"--image-tag", "1.0.0",
			},
			want: "--image-repository",
		},
		{
			name: "blank image tag",
			args: []string{
				"hooks.yaml",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag=",
			},
			want: "--image-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append([]string{"webhooks"}, tt.args...), &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("error does not name %q:\n%s", tt.want, stderr.String())
			}
		})
	}
}

func TestWebhooksCreatesGatewayResources(t *testing.T) {
	namespace := "octoba"
	client := fake.NewSimpleClientset(hookTestObjects(t, namespace)...)
	stream := &hookTestNATS{info: &nats.StreamInfo{Config: nats.StreamConfig{Name: "octoba"}}}
	options := hookTestOptions(t, namespace)

	if err := webhooksClusterWith(context.Background(), client, hookTestConnector(stream), options); err != nil {
		t.Fatalf("webhooksClusterWith() error = %v", err)
	}

	assertHookTestSubjects(t, stream.info.Config.Subjects)
	assertHookTestResources(t, client, namespace, options)
	assertHookTestDeploymentImage(t, client, namespace, "ghcr.io/zon/octoba:1.0.0")
}

func TestWebhooksReplacesGatewayResources(t *testing.T) {
	namespace := "flows"
	objects := append(hookTestObjects(t, namespace),
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: webhooks.ConfigMapName, Namespace: namespace},
			Data:       map[string]string{webhooks.ConfigMapKey: "old config"},
		},
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: webhooks.DeploymentName, Namespace: namespace},
			Spec: appsv1.DeploymentSpec{
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: webhooks.ContainerName, Image: "old:image"}},
					},
				},
			},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: webhooks.ServiceName, Namespace: namespace},
			Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
		},
	)
	client := fake.NewSimpleClientset(objects...)
	stream := &hookTestNATS{info: &nats.StreamInfo{Config: nats.StreamConfig{Name: "octoba"}}}
	options := hookTestOptions(t, namespace)

	if err := webhooksClusterWith(context.Background(), client, hookTestConnector(stream), options); err != nil {
		t.Fatalf("webhooksClusterWith() error = %v", err)
	}

	assertHookTestResources(t, client, namespace, options)
	assertHookTestDeploymentImage(t, client, namespace, "ghcr.io/zon/octoba:1.0.0")
	for _, resource := range []string{"configmaps", "deployments", "services"} {
		if !hookTestSawVerb(client, "update", resource) {
			t.Errorf("webhooks did not update %s", resource)
		}
	}
}

func TestWebhooksAddsSubjectsBeforeResources(t *testing.T) {
	namespace := "octoba"
	client := fake.NewSimpleClientset(hookTestObjects(t, namespace)...)
	stream := &hookTestNATS{
		info: &nats.StreamInfo{Config: nats.StreamConfig{Name: "octoba"}},
		check: func() {
			for _, action := range client.Actions() {
				switch action.GetVerb() {
				case "create", "update":
					switch action.GetResource().Resource {
					case "configmaps", "deployments", "services":
						t.Errorf("webhooks changed %s before updating the stream", action.GetResource().Resource)
					}
				}
			}
		},
	}
	options := hookTestOptions(t, namespace)

	if err := webhooksClusterWith(context.Background(), client, hookTestConnector(stream), options); err != nil {
		t.Fatalf("webhooksClusterWith() error = %v", err)
	}

	lease := hookTestFirstAction(client, "create", "leases")
	configMap := hookTestFirstAction(client, "create", "configmaps")
	deployment := hookTestFirstAction(client, "create", "deployments")
	service := hookTestFirstAction(client, "create", "services")
	if lease < 0 || configMap < 0 || deployment < 0 || service < 0 {
		t.Fatalf("action indexes lease=%d configmap=%d deployment=%d service=%d, want all present", lease, configMap, deployment, service)
	}
	if !(lease < configMap && configMap < deployment && deployment < service) {
		t.Errorf("action order lease=%d configmap=%d deployment=%d service=%d, want lease, ConfigMap, Deployment, Service", lease, configMap, deployment, service)
	}
}

func TestWebhooksMissingSecretOrKeyChangesNothing(t *testing.T) {
	namespace := "octoba"
	tests := []struct {
		name   string
		mutate func([]runtime.Object) []runtime.Object
		want   []string
	}{
		{
			name: "missing TLS Secret",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestRemoveObject(objects, "Secret", "hook-tls")
			},
			want: []string{"hook-tls"},
		},
		{
			name: "missing TLS certificate",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestReplaceSecret(objects, "hook-tls", map[string][]byte{"tls.key": []byte("key")})
			},
			want: []string{"hook-tls", "tls.crt"},
		},
		{
			name: "missing TLS key",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestReplaceSecret(objects, "hook-tls", map[string][]byte{"tls.crt": []byte("cert")})
			},
			want: []string{"hook-tls", "tls.key"},
		},
		{
			name: "missing repo Secret",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestRemoveObject(objects, "Secret", "octoba-hook")
			},
			want: []string{"octoba-hook"},
		},
		{
			name: "missing repo Secret key",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestReplaceSecret(objects, "nested-hook", map[string][]byte{"other": []byte("value")})
			},
			want: []string{"nested-hook", "secret"},
		},
		{
			name: "empty repo Secret key",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestReplaceSecret(objects, "octoba-hook", map[string][]byte{"secret": []byte{}})
			},
			want: []string{"octoba-hook", "secret"},
		},
		{
			name: "missing NATS Secret",
			mutate: func(objects []runtime.Object) []runtime.Object {
				return hookTestRemoveObject(objects, "Secret", "nats")
			},
			want: []string{"nats"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(tt.mutate(hookTestObjects(t, namespace))...)
			options := hookTestOptions(t, namespace)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				t.Fatal("webhooks connected to NATS before validating its inputs")
				return nil, nil
			}

			err := webhooksClusterWith(context.Background(), client, connect, options)

			if err == nil {
				t.Fatalf("webhooksClusterWith() error = nil, want an error naming %v", tt.want)
			}
			for _, part := range tt.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
			assertNoHookTestGatewayMutations(t, client)
		})
	}
}

func TestWebhooksRejectedSubjectChangesNothing(t *testing.T) {
	namespace := "octoba"
	client := fake.NewSimpleClientset(hookTestObjects(t, namespace)...)
	stream := &hookTestNATS{
		info:      &nats.StreamInfo{Config: nats.StreamConfig{Name: "octoba"}},
		updateErr: errors.New("subjects overlap with an existing stream"),
	}
	options := hookTestOptions(t, namespace)

	err := webhooksClusterWith(context.Background(), client, hookTestConnector(stream), options)

	if err == nil {
		t.Fatal("webhooksClusterWith() error = nil, want a rejected subject error")
	}
	for _, part := range []string{"github.zon/octoba.push", "existing stream"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(stream.updates) != 1 {
		t.Errorf("UpdateStream calls = %d, want 1", len(stream.updates))
	}
	assertNoHookTestGatewayMutations(t, client)
}

func TestWebhooksFailedStreamUpdateChangesNothing(t *testing.T) {
	namespace := "octoba"
	client := fake.NewSimpleClientset(hookTestObjects(t, namespace)...)
	stream := &hookTestNATS{infoErr: errors.New("stream is unavailable")}
	options := hookTestOptions(t, namespace)

	err := webhooksClusterWith(context.Background(), client, hookTestConnector(stream), options)

	if err == nil {
		t.Fatal("webhooksClusterWith() error = nil, want a stream update error")
	}
	for _, part := range []string{"octoba", "stream is unavailable"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertNoHookTestGatewayMutations(t, client)
}

func hookTestOptions(t *testing.T, namespace string) webhooksOptions {
	t.Helper()

	return webhooksOptions{
		Config:          hookTestConfigFile(t),
		Namespace:       namespace,
		ImageRepository: "ghcr.io/zon/octoba",
		ImageTag:        "1.0.0",
	}
}

func hookTestConfigFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "webhooks.yaml")
	if err := os.WriteFile(path, []byte(hookTestConfig), 0o644); err != nil {
		t.Fatalf("write webhooks config: %v", err)
	}
	return path
}

func hookTestObjects(t *testing.T, namespace string) []runtime.Object {
	t.Helper()

	return []runtime.Object{
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: namespace},
			Data:       map[string]string{bootstrap.ConfigMapKey: applyClusterConfigData},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: namespace},
			Data:       map[string][]byte{"token": []byte("secret")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "hook-tls", Namespace: namespace},
			Data:       map[string][]byte{"tls.crt": []byte("cert"), "tls.key": []byte("key")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "octoba-hook", Namespace: namespace},
			Data:       map[string][]byte{"secret": []byte("hook-secret")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "nested-hook", Namespace: namespace},
			Data:       map[string][]byte{"secret": []byte("nested-secret")},
		},
	}
}

func hookTestConnector(stream bootstrap.NATSClient) natsConnector {
	return func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
		return stream, nil
	}
}

func hookTestRemoveObject(objects []runtime.Object, kind, name string) []runtime.Object {
	filtered := make([]runtime.Object, 0, len(objects))
	for _, object := range objects {
		if hookTestKind(object) == kind && hookTestObjectName(object) == name {
			continue
		}
		filtered = append(filtered, object)
	}
	return filtered
}

func hookTestReplaceSecret(objects []runtime.Object, name string, data map[string][]byte) []runtime.Object {
	replaced := make([]runtime.Object, len(objects))
	for index, object := range objects {
		secret, ok := object.(*corev1.Secret)
		if !ok || secret.Name != name {
			replaced[index] = object
			continue
		}
		replacement := secret.DeepCopy()
		replacement.Data = data
		replaced[index] = replacement
	}
	return replaced
}

func hookTestObjectName(object runtime.Object) string {
	switch typed := object.(type) {
	case *corev1.ConfigMap:
		return typed.Name
	case *corev1.Secret:
		return typed.Name
	default:
		return ""
	}
}

func hookTestKind(object runtime.Object) string {
	switch object.(type) {
	case *corev1.ConfigMap:
		return "ConfigMap"
	case *corev1.Secret:
		return "Secret"
	default:
		return ""
	}
}

func assertHookTestSubjects(t *testing.T, subjects []string) {
	t.Helper()

	want := []string{"github.zon/nested/repo.issues", "github.zon/octoba.push"}
	if len(subjects) != len(want) {
		t.Fatalf("stream subjects = %v, want %v", subjects, want)
	}
	for index := range want {
		if subjects[index] != want[index] {
			t.Errorf("stream subject %d = %q, want %q", index, subjects[index], want[index])
		}
	}
}

func assertHookTestResources(t *testing.T, client *fake.Clientset, namespace string, options webhooksOptions) {
	t.Helper()

	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(context.Background(), webhooks.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks ConfigMap: %v", err)
	}
	if got := configMap.Data[webhooks.ConfigMapKey]; got != hookTestConfig {
		t.Errorf("webhooks ConfigMap data = %q, want the config file", got)
	}

	deployment, err := client.AppsV1().Deployments(namespace).Get(context.Background(), webhooks.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks Deployment: %v", err)
	}
	if len(deployment.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("Deployment containers = %d, want 1", len(deployment.Spec.Template.Spec.Containers))
	}
	if got := deployment.Spec.Template.Spec.Containers[0].Image; got != options.ImageRepository+":"+options.ImageTag {
		t.Errorf("Deployment image = %q, want %q", got, options.ImageRepository+":"+options.ImageTag)
	}

	service, err := client.CoreV1().Services(namespace).Get(context.Background(), webhooks.ServiceName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks Service: %v", err)
	}
	if len(service.Spec.Ports) != 1 || service.Spec.Ports[0].Port != webhooks.ServicePort {
		t.Errorf("Service ports = %v, want port %d", service.Spec.Ports, webhooks.ServicePort)
	}
}

func assertHookTestDeploymentImage(t *testing.T, client *fake.Clientset, namespace, want string) {
	t.Helper()

	deployment, err := client.AppsV1().Deployments(namespace).Get(context.Background(), webhooks.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks Deployment: %v", err)
	}
	if len(deployment.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("Deployment containers = %d, want 1", len(deployment.Spec.Template.Spec.Containers))
	}
	if got := deployment.Spec.Template.Spec.Containers[0].Image; got != want {
		t.Errorf("Deployment image = %q, want %q", got, want)
	}
}

func hookTestFirstAction(client *fake.Clientset, verb, resource string) int {
	for index, action := range client.Actions() {
		if action.GetVerb() == verb && action.GetResource().Resource == resource {
			return index
		}
	}
	return -1
}

func hookTestSawVerb(client *fake.Clientset, verb, resource string) bool {
	for _, action := range client.Actions() {
		if action.GetVerb() == verb && action.GetResource().Resource == resource {
			return true
		}
	}
	return false
}

func assertNoHookTestGatewayMutations(t *testing.T, client *fake.Clientset) {
	t.Helper()

	for _, action := range client.Actions() {
		switch action.GetVerb() {
		case "create", "update", "patch", "delete", "deletecollection":
			switch action.GetResource().Resource {
			case "configmaps", "deployments", "services":
				t.Errorf("webhooks performed %s on %s", action.GetVerb(), action.GetResource().Resource)
			}
		}
	}
}

type hookTestNATS struct {
	info      *nats.StreamInfo
	infoErr   error
	updateErr error
	updates   []nats.StreamConfig
	check     func()
}

func (f *hookTestNATS) ServerVersion() string { return "2.10.0" }

func (f *hookTestNATS) MaxPayload() int64 { return 1048576 }

func (f *hookTestNATS) StreamInfo(string) (*nats.StreamInfo, error) {
	if f.check != nil {
		f.check()
	}
	if f.infoErr != nil {
		return nil, f.infoErr
	}
	return f.info, nil
}

func (f *hookTestNATS) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	if f.check != nil {
		f.check()
	}
	f.updates = append(f.updates, *config)
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.info = &nats.StreamInfo{Config: *config}
	return f.info, nil
}

func (f *hookTestNATS) Close() {}

func TestWebhooksApplyServiceCreatesAndReplaces(t *testing.T) {
	namespace := "octoba"
	client := fake.NewSimpleClientset()

	desired, err := webhooks.RenderResources(namespace, hookTestLoadedConfig(t), webhooks.NATSConfig{Secret: "nats"}, "octoba:1")
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	if err := webhooks.ApplyService(context.Background(), client.CoreV1().Services(namespace), desired.Service); err != nil {
		t.Fatalf("ApplyService() create error = %v", err)
	}
	desired.Service.Spec.Ports[0].Port = 8443
	if err := webhooks.ApplyService(context.Background(), client.CoreV1().Services(namespace), desired.Service); err != nil {
		t.Fatalf("ApplyService() replace error = %v", err)
	}

	service, err := client.CoreV1().Services(namespace).Get(context.Background(), webhooks.ServiceName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Service: %v", err)
	}
	if service.Spec.Ports[0].Port != 8443 {
		t.Errorf("Service port = %d, want 8443", service.Spec.Ports[0].Port)
	}
}

func hookTestLoadedConfig(t *testing.T) *webhooks.Config {
	t.Helper()

	config, err := webhooks.Load(hookTestConfigFile(t))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return config
}
