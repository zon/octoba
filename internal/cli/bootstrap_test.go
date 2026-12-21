package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBootstrapFlags(t *testing.T) {
	required := []string{"--nats-url", "nats://nats.octoba.svc:4222"}

	tests := []struct {
		name string
		args []string
		want bootstrapOptions
	}{
		{
			name: "defaults",
			args: required,
			want: bootstrapOptions{
				Namespace:       "octoba",
				NATSURL:         "nats://nats.octoba.svc:4222",
				NATSSecret:      "nats",
				NATSStream:      "octoba",
				DispatchTimeout: time.Hour,
			},
		},
		{
			name: "every flag",
			args: []string{
				"--context", "kind-test",
				"--namespace", "flows",
				"--nats-url", "nats://nats.flows.svc:4222",
				"--nats-secret", "credentials",
				"--nats-stream", "orders",
				"--dispatch-timeout", "30m",
			},
			want: bootstrapOptions{
				Context:         "kind-test",
				Namespace:       "flows",
				NATSURL:         "nats://nats.flows.svc:4222",
				NATSSecret:      "credentials",
				NATSStream:      "orders",
				DispatchTimeout: 30 * time.Minute,
			},
		},
		{
			name: "short namespace flag",
			args: append([]string{"-n", "flows"}, required...),
			want: bootstrapOptions{
				Namespace:       "flows",
				NATSURL:         "nats://nats.octoba.svc:4222",
				NATSSecret:      "nats",
				NATSStream:      "octoba",
				DispatchTimeout: time.Hour,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var app App
			parser, err := kong.New(
				&app,
				kong.Name("octoba"),
				kong.Exit(func(int) {}),
			)
			if err != nil {
				t.Fatalf("kong.New() error = %v", err)
			}

			args := append([]string{"bootstrap"}, tt.args...)
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}

			got, err := app.Bootstrap.options(app.Context)
			if err != nil {
				t.Fatalf("options() error = %v", err)
			}
			assertBootstrapOptions(t, got, tt.want)
		})
	}
}

func TestBootstrapRunStopsWhenContextIsCanceled(t *testing.T) {
	setCLIKubeconfig(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	command := &BootstrapCmd{
		Namespace:       "octoba",
		NATSURL:         "nats://nats.octoba.svc:4222",
		NATSSecret:      "nats",
		NATSStream:      "octoba",
		DispatchTimeout: "1h",
	}
	err := command.run(ctx, &App{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run() error = %v, want context.Canceled", err)
	}
}

func TestBootstrapHelpShowsAcceptedFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"bootstrap", "--help"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	for _, flag := range []string{
		"--context",
		"--namespace",
		"--nats-url",
		"--nats-secret",
		"--nats-stream",
		"--dispatch-timeout",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("bootstrap help does not list %q:\n%s", flag, stdout.String())
		}
	}
	for _, flag := range []string{
		"--nats-max-payload",
		"--dispatch-attempts",
		"--workflow-ttl",
		"--image-repository",
		"--image-tag",
	} {
		if strings.Contains(stdout.String(), flag) {
			t.Errorf("bootstrap help lists removed flag %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("bootstrap help wrote to stderr:\n%s", stderr.String())
	}
}

func TestBootstrapRejectsRemovedFlags(t *testing.T) {
	required := []string{"--nats-url", "nats://nats.octoba.svc:4222"}

	tests := []struct {
		name string
		args []string
		flag string
	}{
		{name: "nats max payload", args: []string{"--nats-max-payload", "1M"}, flag: "--nats-max-payload"},
		{name: "dispatch attempts", args: []string{"--dispatch-attempts", "3"}, flag: "--dispatch-attempts"},
		{name: "workflow ttl", args: []string{"--workflow-ttl", "24h"}, flag: "--workflow-ttl"},
		{name: "image repository", args: []string{"--image-repository", "ghcr.io/zon/octoba"}, flag: "--image-repository"},
		{name: "image tag", args: []string{"--image-tag", "1.0.0"}, flag: "--image-tag"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append(append([]string{"bootstrap"}, required...), tt.args...), &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.flag) {
				t.Errorf("error does not name %q:\n%s", tt.flag, stderr.String())
			}
		})
	}
}

func TestBootstrapFlagErrors(t *testing.T) {
	required := []string{"--nats-url", "nats://nats.octoba.svc:4222"}

	tests := []struct {
		name string
		args []string
		flag string
	}{
		{
			name: "missing nats url",
			args: nil,
			flag: "--nats-url",
		},
		{
			name: "missing nats url value",
			args: []string{"--nats-url"},
			flag: "--nats-url",
		},
		{
			name: "missing namespace value",
			args: append(required, "--namespace="),
			flag: "--namespace",
		},
		{
			name: "missing secret value",
			args: append(required, "--nats-secret="),
			flag: "--nats-secret",
		},
		{
			name: "missing stream value",
			args: append(required, "--nats-stream="),
			flag: "--nats-stream",
		},
		{
			name: "invalid dispatch timeout",
			args: append(required, "--dispatch-timeout", "soon"),
			flag: "--dispatch-timeout",
		},
		{
			name: "missing dispatch timeout value",
			args: append(required, "--dispatch-timeout="),
			flag: "--dispatch-timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(append([]string{"bootstrap"}, tt.args...), &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.flag) {
				t.Errorf("error does not name %q:\n%s", tt.flag, stderr.String())
			}
		})
	}
}

func TestBootstrapReadsNATSSecret(t *testing.T) {
	tests := []struct {
		name    string
		secrets []runtime.Object
		secret  string
		wantErr []string
	}{
		{
			name:    "missing secret",
			secret:  "missing",
			wantErr: []string{"NATS Secret", "missing"},
		},
		{
			name: "conflicting auth methods",
			secrets: []runtime.Object{&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data: map[string][]byte{
					"username": []byte("octoba"),
					"token":    []byte("secret"),
				},
			}},
			secret:  "nats",
			wantErr: []string{"multiple auth methods", "basic", "token"},
		},
		{
			name: "incomplete basic auth",
			secrets: []runtime.Object{&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data:       map[string][]byte{"username": []byte("octoba")},
			}},
			secret:  "nats",
			wantErr: []string{"basic", "password"},
		},
		{
			name: "incomplete client certificate",
			secrets: []runtime.Object{&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data: map[string][]byte{
					"token":   []byte("secret"),
					"ca.crt":  []byte("ca"),
					"tls.crt": []byte("cert"),
				},
			}},
			secret:  "nats",
			wantErr: []string{"tls.key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(tt.secrets...)
			options := bootstrapOptions{
				Namespace:  "octoba",
				NATSURL:    "nats://nats.octoba.svc:4222",
				NATSSecret: tt.secret,
			}

			err := bootstrapCluster(context.Background(), client, options)

			if err == nil {
				t.Fatalf("bootstrapCluster() error = nil, want error containing %v", tt.wantErr)
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestBootstrapValidatesNATS(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Data:       map[string][]byte{"token": []byte("secret")},
	}
	valid := nats.StreamConfig{
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}

	tests := []struct {
		name    string
		version string
		stream  *nats.StreamInfo
		err     error
		wantErr []string
	}{
		{
			name:    "old server",
			version: "2.9.0",
			stream:  validStream(),
			wantErr: []string{"server version", "2.15.4"},
		},
		{
			name:    "missing stream",
			version: "2.15.4",
			err:     nats.ErrStreamNotFound,
			wantErr: []string{"stream", "octoba"},
		},
		{
			name:    "unsupported retention",
			version: "2.15.4",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.InterestPolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}},
			wantErr: []string{"retention"},
		},
		{
			name:    "max age does not cover the dispatch timeout",
			version: "2.15.4",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 30 * time.Minute, Duplicates: 2 * time.Hour}},
			wantErr: []string{"max_age", "dispatch timeout"},
		},
		{
			name:    "duplicate window is too short",
			version: "2.15.4",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 24 * time.Hour, Duplicates: 30 * time.Minute}},
			wantErr: []string{"duplicate_window", "dispatch timeout"},
		},
		{
			name:    "duplicate window exceeds max age",
			version: "2.15.4",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 2 * time.Hour, Duplicates: 3 * time.Hour}},
			wantErr: []string{"duplicate_window", "max_age"},
		},
		{
			name:    "valid stream",
			version: "2.15.4",
			stream:  &nats.StreamInfo{Config: valid},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: tt.version, stream: tt.stream, err: tt.err}, nil
			}
			options := bootstrapOptions{
				Namespace:       "octoba",
				NATSURL:         "nats://nats.octoba.svc:4222",
				NATSSecret:      "nats",
				NATSStream:      "octoba",
				DispatchTimeout: time.Hour,
			}

			err := bootstrapClusterWith(context.Background(), client, connect, options)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("bootstrapClusterWith() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}
		})
	}
}

func TestBootstrapChangesNoResources(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
	}{
		{name: "default namespace", namespace: "octoba"},
		{name: "custom namespace", namespace: "flows"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: tt.namespace},
				Data:       map[string][]byte{"token": []byte("secret")},
			}
			objects := append(sentinelBootstrapResources(tt.namespace), secret)
			client := fake.NewSimpleClientset(objects...)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.15.4", stream: validStream()}, nil
			}
			options := bootstrapOptions{
				Namespace:       tt.namespace,
				NATSURL:         "nats://nats.octoba.svc:4222",
				NATSSecret:      "nats",
				NATSStream:      "octoba",
				DispatchTimeout: time.Hour,
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			assertNoBootstrapMutations(t, client)
			assertSentinelBootstrapResources(t, client, tt.namespace)
		})
	}
}

func sentinelBootstrapResources(namespace string) []runtime.Object {
	return []runtime.Object{
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      bootstrap.ConfigMapName,
				Namespace: namespace,
				Labels:    map[string]string{"sentinel": "configmap"},
			},
			Data: map[string]string{bootstrap.ConfigMapKey: "sentinel"},
		},
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      bootstrap.DeploymentName,
				Namespace: namespace,
				Labels:    map[string]string{"sentinel": "deployment"},
			},
			Spec: appsv1.DeploymentSpec{
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{
							Name:  bootstrap.ContainerName,
							Image: "sentinel:image",
						}},
					},
				},
			},
		},
		&corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      bootstrap.ServiceAccountName,
				Namespace: namespace,
				Labels:    map[string]string{"sentinel": "serviceaccount"},
			},
		},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{
				Name:   bootstrap.ClusterRoleName,
				Labels: map[string]string{"sentinel": "clusterrole"},
			},
		},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{
				Name:   bootstrap.WorkflowClusterRoleName,
				Labels: map[string]string{"sentinel": "workflow-clusterrole"},
			},
		},
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:      bootstrap.RoleBindingName,
				Namespace: namespace,
				Labels:    map[string]string{"sentinel": "rolebinding"},
			},
		},
	}
}

func assertNoBootstrapMutations(t *testing.T, client *fake.Clientset) {
	t.Helper()

	for _, action := range client.Actions() {
		switch action.GetVerb() {
		case "create", "update", "patch", "delete", "deletecollection":
			t.Errorf("bootstrap performed %s on %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
}

func assertSentinelBootstrapResources(t *testing.T, client *fake.Clientset, namespace string) {
	t.Helper()

	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	if got := configMap.Data[bootstrap.ConfigMapKey]; got != "sentinel" {
		t.Errorf("ConfigMap %s = %q, want unchanged sentinel value", bootstrap.ConfigMapKey, got)
	}

	deployment, err := client.AppsV1().Deployments(namespace).Get(context.Background(), bootstrap.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher Deployment: %v", err)
	}
	if len(deployment.Spec.Template.Spec.Containers) != 1 || deployment.Spec.Template.Spec.Containers[0].Image != "sentinel:image" {
		t.Errorf("Deployment containers = %+v, want unchanged sentinel image", deployment.Spec.Template.Spec.Containers)
	}

	serviceAccount, err := client.CoreV1().ServiceAccounts(namespace).Get(context.Background(), bootstrap.ServiceAccountName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ServiceAccount: %v", err)
	}
	if got := serviceAccount.Labels["sentinel"]; got != "serviceaccount" {
		t.Errorf("ServiceAccount sentinel label = %q, want unchanged", got)
	}

	clusterRole, err := client.RbacV1().ClusterRoles().Get(context.Background(), bootstrap.ClusterRoleName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ClusterRole: %v", err)
	}
	if got := clusterRole.Labels["sentinel"]; got != "clusterrole" {
		t.Errorf("ClusterRole sentinel label = %q, want unchanged", got)
	}

	workflowClusterRole, err := client.RbacV1().ClusterRoles().Get(context.Background(), bootstrap.WorkflowClusterRoleName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get workflow ClusterRole: %v", err)
	}
	if got := workflowClusterRole.Labels["sentinel"]; got != "workflow-clusterrole" {
		t.Errorf("workflow ClusterRole sentinel label = %q, want unchanged", got)
	}

	roleBinding, err := client.RbacV1().RoleBindings(namespace).Get(context.Background(), bootstrap.RoleBindingName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher RoleBinding: %v", err)
	}
	if got := roleBinding.Labels["sentinel"]; got != "rolebinding" {
		t.Errorf("RoleBinding sentinel label = %q, want unchanged", got)
	}
}

func assertBootstrapOptions(t *testing.T, got, want bootstrapOptions) {
	t.Helper()

	if got.Context != want.Context {
		t.Errorf("Context = %q, want %q", got.Context, want.Context)
	}
	if got.Namespace != want.Namespace {
		t.Errorf("Namespace = %q, want %q", got.Namespace, want.Namespace)
	}
	if got.NATSURL != want.NATSURL {
		t.Errorf("NATSURL = %q, want %q", got.NATSURL, want.NATSURL)
	}
	if got.NATSSecret != want.NATSSecret {
		t.Errorf("NATSSecret = %q, want %q", got.NATSSecret, want.NATSSecret)
	}
	if got.NATSStream != want.NATSStream {
		t.Errorf("NATSStream = %q, want %q", got.NATSStream, want.NATSStream)
	}
	if got.DispatchTimeout != want.DispatchTimeout {
		t.Errorf("DispatchTimeout = %s, want %s", got.DispatchTimeout, want.DispatchTimeout)
	}
}

func validStream() *nats.StreamInfo {
	return &nats.StreamInfo{Config: nats.StreamConfig{
		Name:       "octoba",
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}}
}

type cliFakeNATS struct {
	version    string
	maxPayload int64
	stream     *nats.StreamInfo
	err        error
}

func (f *cliFakeNATS) ServerVersion() string {
	return f.version
}

func (f *cliFakeNATS) MaxPayload() int64 {
	return f.maxPayload
}

func (f *cliFakeNATS) StreamInfo(string) (*nats.StreamInfo, error) {
	return f.stream, f.err
}

func (f *cliFakeNATS) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return f.stream, f.err
}

func (f *cliFakeNATS) Close() {}
