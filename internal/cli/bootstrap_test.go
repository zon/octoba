package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"go.yaml.in/yaml/v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBootstrapFlags(t *testing.T) {
	required := []string{
		"--nats-url", "nats://nats.octoba.svc:4222",
		"--image-repository", "ghcr.io/zon/octoba",
		"--image-tag", "1.0.0",
	}

	tests := []struct {
		name string
		args []string
		want bootstrapOptions
	}{
		{
			name: "defaults",
			args: required,
			want: bootstrapOptions{
				Namespace:        "octoba",
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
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
				"--nats-max-payload", "512K",
				"--dispatch-attempts", "3",
				"--dispatch-timeout", "30m",
				"--workflow-ttl", "24h",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "2.0.0",
			},
			want: bootstrapOptions{
				Context:          "kind-test",
				Namespace:        "flows",
				NATSURL:          "nats://nats.flows.svc:4222",
				NATSSecret:       "credentials",
				NATSStream:       "orders",
				NATSMaxPayload:   quantity("512k"),
				DispatchAttempts: 3,
				DispatchTimeout:  30 * time.Minute,
				WorkflowTTL:      24 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "2.0.0",
			},
		},
		{
			name: "short namespace flag",
			args: append([]string{"-n", "flows"}, required...),
			want: bootstrapOptions{
				Namespace:        "flows",
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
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

func TestBootstrapHelpShowsFlags(t *testing.T) {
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
		"--nats-max-payload",
		"--dispatch-attempts",
		"--dispatch-timeout",
		"--workflow-ttl",
		"--image-repository",
		"--image-tag",
	} {
		if !strings.Contains(stdout.String(), flag) {
			t.Errorf("bootstrap help does not list %q:\n%s", flag, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("bootstrap help wrote to stderr:\n%s", stderr.String())
	}
}

func TestBootstrapFlagErrors(t *testing.T) {
	required := []string{
		"--nats-url", "nats://nats.octoba.svc:4222",
		"--image-repository", "ghcr.io/zon/octoba",
		"--image-tag", "1.0.0",
	}

	tests := []struct {
		name string
		args []string
		flag string
	}{
		{
			name: "missing nats url",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			},
			flag: "--nats-url",
		},
		{
			name: "missing nats url value",
			args: []string{
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
				"--nats-url",
			},
			flag: "--nats-url",
		},
		{
			name: "missing image repository",
			args: []string{
				"--nats-url", "nats://nats.octoba.svc:4222",
				"--image-tag", "1.0.0",
			},
			flag: "--image-repository",
		},
		{
			name: "missing image tag",
			args: []string{
				"--nats-url", "nats://nats.octoba.svc:4222",
				"--image-repository", "ghcr.io/zon/octoba",
			},
			flag: "--image-tag",
		},
		{
			name: "missing namespace value",
			args: append(required, "--namespace="),
			flag: "--namespace",
		},
		{
			name: "missing stream value",
			args: append(required, "--nats-stream="),
			flag: "--nats-stream",
		},
		{
			name: "invalid attempt count",
			args: append(required, "--dispatch-attempts", "many"),
			flag: "--dispatch-attempts",
		},
		{
			name: "zero attempt count",
			args: append(required, "--dispatch-attempts", "0"),
			flag: "--dispatch-attempts",
		},
		{
			name: "missing attempt count value",
			args: append(required, "--dispatch-attempts="),
			flag: "--dispatch-attempts",
		},
		{
			name: "invalid quantity",
			args: append(required, "--nats-max-payload", "large"),
			flag: "--nats-max-payload",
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
		{
			name: "invalid workflow ttl",
			args: append(required, "--workflow-ttl", "forever"),
			flag: "--workflow-ttl",
		},
		{
			name: "missing workflow ttl value",
			args: append(required, "--workflow-ttl="),
			flag: "--workflow-ttl",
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
			wantErr: []string{"missing"},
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
			wantErr: []string{"basic", "token"},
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
			wantErr: []string{"server version", "2.10"},
		},
		{
			name:    "missing stream",
			version: "2.10.0",
			err:     nats.ErrStreamNotFound,
			wantErr: []string{"stream", "octoba"},
		},
		{
			name:    "unsupported retention",
			version: "2.10.0",
			stream:  &nats.StreamInfo{Config: nats.StreamConfig{Retention: nats.InterestPolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}},
			wantErr: []string{"retention"},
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

			if err == nil {
				t.Fatalf("bootstrapClusterWith() error = nil, want error containing %v", tt.wantErr)
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestBootstrapValidationFailureLeavesResourcesUnchanged(t *testing.T) {
	secret := func(data map[string][]byte) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "nats"},
			Data:       data,
		}
	}
	stream := func(config nats.StreamConfig) *nats.StreamInfo {
		config.Name = "octoba"
		return &nats.StreamInfo{Config: config}
	}
	validStreamConfig := nats.StreamConfig{
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}

	tests := []struct {
		name      string
		secret    *corev1.Secret
		version   string
		stream    *nats.StreamInfo
		streamErr error
		mutate    func(*bootstrapOptions)
		wantErr   []string
	}{
		{
			name:    "missing secret",
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			wantErr: []string{"NATS Secret", "nats"},
		},
		{
			name:    "conflicting auth methods",
			secret:  secret(map[string][]byte{"username": []byte("octoba"), "token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			wantErr: []string{"multiple auth methods"},
		},
		{
			name:    "incomplete basic auth",
			secret:  secret(map[string][]byte{"username": []byte("octoba")}),
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			wantErr: []string{"password"},
		},
		{
			name:    "partial client certificate",
			secret:  secret(map[string][]byte{"token": []byte("secret"), "ca.crt": []byte("ca"), "tls.crt": []byte("cert")}),
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			wantErr: []string{"tls.key"},
		},
		{
			name:    "old server",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.9.0",
			stream:  stream(validStreamConfig),
			wantErr: []string{"server version", "2.10"},
		},
		{
			name:      "missing stream",
			secret:    secret(map[string][]byte{"token": []byte("secret")}),
			version:   "2.10.0",
			streamErr: nats.ErrStreamNotFound,
			wantErr:   []string{"stream", "octoba"},
		},
		{
			name:    "unsupported retention",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(nats.StreamConfig{Retention: nats.InterestPolicy, MaxAge: 24 * time.Hour, Duplicates: 2 * time.Hour}),
			wantErr: []string{"retention"},
		},
		{
			name:    "max age does not cover the dispatch timeout",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 30 * time.Minute, Duplicates: 2 * time.Hour}),
			wantErr: []string{"max_age", "dispatch timeout"},
		},
		{
			name:    "duplicate window is too short",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 24 * time.Hour, Duplicates: 30 * time.Minute}),
			wantErr: []string{"duplicate_window", "dispatch timeout"},
		},
		{
			name:    "duplicate window exceeds max age",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(nats.StreamConfig{Retention: nats.LimitsPolicy, MaxAge: 2 * time.Hour, Duplicates: 3 * time.Hour}),
			wantErr: []string{"duplicate_window", "max_age"},
		},
		{
			name:    "missing image repository",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			mutate: func(options *bootstrapOptions) {
				options.ImageRepository = ""
			},
			wantErr: []string{"--image-repository"},
		},
		{
			name:    "missing image tag",
			secret:  secret(map[string][]byte{"token": []byte("secret")}),
			version: "2.10.0",
			stream:  stream(validStreamConfig),
			mutate: func(options *bootstrapOptions) {
				options.ImageTag = ""
			},
			wantErr: []string{"--image-tag"},
		},
	}

	for _, tt := range tests {
		for _, namespace := range []string{"octoba", "flows"} {
			t.Run(tt.name+"/"+namespace, func(t *testing.T) {
				objects := sentinelBootstrapResources(namespace)
				if tt.secret != nil {
					seeded := tt.secret.DeepCopy()
					seeded.Namespace = namespace
					objects = append(objects, seeded)
				}
				client := fake.NewSimpleClientset(objects...)
				options := bootstrapOptions{
					Namespace:        namespace,
					NATSURL:          "nats://nats.octoba.svc:4222",
					NATSSecret:       "nats",
					NATSStream:       "octoba",
					DispatchAttempts: 5,
					DispatchTimeout:  time.Hour,
					WorkflowTTL:      168 * time.Hour,
					ImageRepository:  "ghcr.io/zon/octoba",
					ImageTag:         "1.0.0",
				}
				if tt.mutate != nil {
					tt.mutate(&options)
				}
				connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
					return &cliFakeNATS{version: tt.version, stream: tt.stream, err: tt.streamErr}, nil
				}

				err := bootstrapClusterWith(context.Background(), client, connect, options)

				if err == nil {
					t.Fatalf("bootstrapClusterWith() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				assertNoBootstrapMutations(t, client)
				assertSentinelBootstrapResources(t, client, namespace)
			})
		}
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

func TestBootstrapCreatesClusterConfigMap(t *testing.T) {
	tests := []struct {
		name        string
		namespace   string
		data        map[string][]byte
		maxPayload  int64
		requested   *resource.Quantity
		stream      string
		wantAuth    string
		wantTLS     bool
		wantPayload string
	}{
		{
			name:        "defaults to the server payload",
			namespace:   "octoba",
			data:        map[string][]byte{"username": []byte("octoba"), "password": []byte("secret"), "ca.crt": []byte("ca")},
			maxPayload:  1048576,
			stream:      "octoba",
			wantAuth:    "basic",
			wantTLS:     true,
			wantPayload: "1Mi",
		},
		{
			name:        "basic without TLS records the connection",
			namespace:   "octoba",
			data:        map[string][]byte{"username": []byte("octoba"), "password": []byte("secret")},
			maxPayload:  1048576,
			stream:      "orders",
			wantAuth:    "basic",
			wantPayload: "1Mi",
		},
		{
			name:        "custom namespace and requested payload",
			namespace:   "flows",
			data:        map[string][]byte{"token": []byte("secret")},
			maxPayload:  1048576,
			requested:   quantity("512k"),
			stream:      "orders",
			wantAuth:    "token",
			wantPayload: "512k",
		},
		{
			name:        "credential auth",
			namespace:   "octoba",
			data:        map[string][]byte{"creds": []byte("secret")},
			maxPayload:  1048576,
			stream:      "octoba",
			wantAuth:    "credential",
			wantPayload: "1Mi",
		},
		{
			name:        "nkey auth",
			namespace:   "octoba",
			data:        map[string][]byte{"nkey": []byte("secret")},
			maxPayload:  1048576,
			stream:      "octoba",
			wantAuth:    "nkey",
			wantPayload: "1Mi",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: tt.namespace},
				Data:       tt.data,
			}
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: tt.maxPayload}, nil
			}
			options := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       tt.stream,
				NATSMaxPayload:   tt.requested,
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			configMap, err := client.CoreV1().ConfigMaps(tt.namespace).Get(context.Background(), "cluster", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get cluster ConfigMap: %v", err)
			}
			var rendered struct {
				NATS struct {
					URL    string `yaml:"url"`
					Secret string `yaml:"secret"`
					Auth   string `yaml:"auth"`
					TLS    bool   `yaml:"tls"`
					Stream string `yaml:"stream"`
				} `yaml:"nats"`
				Limits struct {
					NATSPayload      string `yaml:"natsPayload"`
					DispatchAttempts int    `yaml:"dispatchAttempts"`
					DispatchTimeout  string `yaml:"dispatchTimeout"`
					WorkflowTTL      string `yaml:"workflowTTL"`
				} `yaml:"limits"`
			}
			if err := yaml.Unmarshal([]byte(configMap.Data["cluster.yaml"]), &rendered); err != nil {
				t.Fatalf("decode cluster.yaml: %v", err)
			}

			if rendered.NATS.URL != options.NATSURL {
				t.Errorf("nats.url = %q, want %q", rendered.NATS.URL, options.NATSURL)
			}
			if rendered.NATS.Secret != options.NATSSecret {
				t.Errorf("nats.secret = %q, want %q", rendered.NATS.Secret, options.NATSSecret)
			}
			if rendered.NATS.Stream != options.NATSStream {
				t.Errorf("nats.stream = %q, want %q", rendered.NATS.Stream, options.NATSStream)
			}
			if rendered.NATS.Auth != tt.wantAuth {
				t.Errorf("nats.auth = %q, want %q", rendered.NATS.Auth, tt.wantAuth)
			}
			if rendered.NATS.TLS != tt.wantTLS {
				t.Errorf("nats.tls = %v, want %v", rendered.NATS.TLS, tt.wantTLS)
			}
			gotPayload, err := resource.ParseQuantity(rendered.Limits.NATSPayload)
			if err != nil {
				t.Fatalf("parse limits.natsPayload %q: %v", rendered.Limits.NATSPayload, err)
			}
			wantPayload := resource.MustParse(tt.wantPayload)
			if gotPayload.Cmp(wantPayload) != 0 {
				t.Errorf("limits.natsPayload = %s, want %s", gotPayload.String(), wantPayload.String())
			}
			if rendered.Limits.DispatchAttempts != options.DispatchAttempts {
				t.Errorf("limits.dispatchAttempts = %d, want %d", rendered.Limits.DispatchAttempts, options.DispatchAttempts)
			}
			gotTimeout, err := time.ParseDuration(rendered.Limits.DispatchTimeout)
			if err != nil {
				t.Fatalf("parse limits.dispatchTimeout %q: %v", rendered.Limits.DispatchTimeout, err)
			}
			if gotTimeout != options.DispatchTimeout {
				t.Errorf("limits.dispatchTimeout = %s, want %s", gotTimeout, options.DispatchTimeout)
			}
			gotTTL, err := time.ParseDuration(rendered.Limits.WorkflowTTL)
			if err != nil {
				t.Fatalf("parse limits.workflowTTL %q: %v", rendered.Limits.WorkflowTTL, err)
			}
			if gotTTL != options.WorkflowTTL {
				t.Errorf("limits.workflowTTL = %s, want %s", gotTTL, options.WorkflowTTL)
			}
		})
	}
}

func TestBootstrapRecordsLimitDefaults(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		serverMax    int64
		wantPayload  string
		wantAttempts int
		wantTimeout  string
		wantTTL      string
	}{
		{
			name:         "documented defaults use the server payload",
			serverMax:    1048576,
			wantPayload:  "1Mi",
			wantAttempts: 5,
			wantTimeout:  "1h",
			wantTTL:      "168h",
		},
		{
			name:         "requested payload below the server maximum",
			args:         []string{"--nats-max-payload", "512K"},
			serverMax:    1048576,
			wantPayload:  "512k",
			wantAttempts: 5,
			wantTimeout:  "1h",
			wantTTL:      "168h",
		},
		{
			name:         "requested payload above the server maximum",
			args:         []string{"--nats-max-payload", "2M"},
			serverMax:    1048576,
			wantPayload:  "1Mi",
			wantAttempts: 5,
			wantTimeout:  "1h",
			wantTTL:      "168h",
		},
		{
			name:         "explicit limits",
			args:         []string{"--dispatch-attempts", "3", "--dispatch-timeout", "30m", "--workflow-ttl", "24h"},
			serverMax:    1048576,
			wantPayload:  "1Mi",
			wantAttempts: 3,
			wantTimeout:  "30m",
			wantTTL:      "24h",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{
				"bootstrap",
				"--nats-url", "nats://nats.octoba.svc:4222",
				"--image-repository", "ghcr.io/zon/octoba",
				"--image-tag", "1.0.0",
			}, tt.args...)
			var app App
			parser, err := kong.New(&app, kong.Name("octoba"), kong.Exit(func(int) {}))
			if err != nil {
				t.Fatalf("kong.New() error = %v", err)
			}
			if _, err := parser.Parse(args); err != nil {
				t.Fatalf("Parse(%v) error = %v", args, err)
			}
			options, err := app.Bootstrap.options(app.Context)
			if err != nil {
				t.Fatalf("options() error = %v", err)
			}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: options.Namespace},
				Data:       map[string][]byte{"token": []byte("secret")},
			}
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: tt.serverMax}, nil
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			configMap, err := client.CoreV1().ConfigMaps(options.Namespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get cluster ConfigMap: %v", err)
			}
			var rendered struct {
				Limits struct {
					NATSPayload      string `yaml:"natsPayload"`
					DispatchAttempts int    `yaml:"dispatchAttempts"`
					DispatchTimeout  string `yaml:"dispatchTimeout"`
					WorkflowTTL      string `yaml:"workflowTTL"`
				} `yaml:"limits"`
			}
			if err := yaml.Unmarshal([]byte(configMap.Data[bootstrap.ConfigMapKey]), &rendered); err != nil {
				t.Fatalf("decode cluster.yaml: %v", err)
			}

			gotPayload, err := resource.ParseQuantity(rendered.Limits.NATSPayload)
			if err != nil {
				t.Fatalf("parse limits.natsPayload %q: %v", rendered.Limits.NATSPayload, err)
			}
			wantPayload := resource.MustParse(tt.wantPayload)
			if gotPayload.Cmp(wantPayload) != 0 {
				t.Errorf("limits.natsPayload = %s, want %s", gotPayload.String(), wantPayload.String())
			}
			if rendered.Limits.DispatchAttempts != tt.wantAttempts {
				t.Errorf("limits.dispatchAttempts = %d, want %d", rendered.Limits.DispatchAttempts, tt.wantAttempts)
			}
			if rendered.Limits.DispatchTimeout != tt.wantTimeout {
				t.Errorf("limits.dispatchTimeout = %q, want %q", rendered.Limits.DispatchTimeout, tt.wantTimeout)
			}
			if rendered.Limits.WorkflowTTL != tt.wantTTL {
				t.Errorf("limits.workflowTTL = %q, want %q", rendered.Limits.WorkflowTTL, tt.wantTTL)
			}
		})
	}
}

func TestBootstrapCreatesDispatcherDeployment(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		image     string
	}{
		{
			name:      "default namespace",
			namespace: "octoba",
			image:     "ghcr.io/zon/octoba:1.0.0",
		},
		{
			name:      "custom namespace and image",
			namespace: "flows",
			image:     "ghcr.io/zon/octoba:2.0.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: tt.namespace},
				Data:       map[string][]byte{"token": []byte("secret")},
			}
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: 1048576}, nil
			}
			options := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  strings.Split(tt.image, ":")[0],
				ImageTag:         strings.Split(tt.image, ":")[1],
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			list, err := client.AppsV1().Deployments(tt.namespace).List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list Deployments: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("got %d Deployments, want 1", len(list.Items))
			}
			deployment := list.Items[0]
			if deployment.Name != bootstrap.DeploymentName {
				t.Errorf("Deployment name = %q, want %q", deployment.Name, bootstrap.DeploymentName)
			}
			if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
				t.Errorf("Replicas = %v, want 1", deployment.Spec.Replicas)
			}
			if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
				t.Errorf("Strategy.Type = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
			}
			if len(deployment.Spec.Template.Spec.Containers) != 1 {
				t.Fatalf("got %d containers, want 1", len(deployment.Spec.Template.Spec.Containers))
			}
			container := deployment.Spec.Template.Spec.Containers[0]
			if container.Image != tt.image {
				t.Errorf("container image = %q, want %q", container.Image, tt.image)
			}
			if strings.Join(container.Command, " ") != "octoba dispatcher" {
				t.Errorf("container command = %v, want octoba dispatcher", container.Command)
			}
			assertDispatcherNATSMount(t, &deployment, options.NATSSecret)

			env := make(map[string]string, len(container.Env))
			for _, variable := range container.Env {
				env[variable.Name] = variable.Value
			}
			wantEnv := map[string]string{
				bootstrap.EnvNATSURL:          options.NATSURL,
				bootstrap.EnvNATSSecret:       options.NATSSecret,
				bootstrap.EnvNATSAuth:         "token",
				bootstrap.EnvNATSTLS:          "false",
				bootstrap.EnvNATSStream:       options.NATSStream,
				bootstrap.EnvNATSMaxPayload:   "1Mi",
				bootstrap.EnvDispatchAttempts: "5",
				bootstrap.EnvDispatchTimeout:  "1h",
				bootstrap.EnvWorkflowTTL:      "168h",
			}
			for name, want := range wantEnv {
				if env[name] != want {
					t.Errorf("environment %s = %q, want %q", name, env[name], want)
				}
			}
		})
	}
}

func TestBootstrapCreatesDispatcherPermissions(t *testing.T) {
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
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: 1048576}, nil
			}
			options := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			serviceAccount, err := client.CoreV1().ServiceAccounts(tt.namespace).Get(context.Background(), bootstrap.ServiceAccountName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher ServiceAccount: %v", err)
			}
			if serviceAccount.Namespace != tt.namespace {
				t.Errorf("ServiceAccount namespace = %q, want %q", serviceAccount.Namespace, tt.namespace)
			}
			if serviceAccount.Labels["app.kubernetes.io/component"] != "common" {
				t.Errorf("ServiceAccount component label = %q, want %q", serviceAccount.Labels["app.kubernetes.io/component"], "common")
			}

			clusterRole, err := client.RbacV1().ClusterRoles().Get(context.Background(), bootstrap.ClusterRoleName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher ClusterRole: %v", err)
			}
			if clusterRole.Labels["app.kubernetes.io/component"] != "common" {
				t.Errorf("ClusterRole component label = %q, want %q", clusterRole.Labels["app.kubernetes.io/component"], "common")
			}
			assertPolicyRule(t, clusterRole.Rules, "", "configmaps", []string{"list", "watch", "create", "get", "update", "delete"})
			assertPolicyRule(t, clusterRole.Rules, "argoproj.io", "workflows", []string{"create", "get"})

			workflowClusterRole, err := client.RbacV1().ClusterRoles().Get(context.Background(), bootstrap.WorkflowClusterRoleName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get workflow ClusterRole: %v", err)
			}
			if workflowClusterRole.Labels["app.kubernetes.io/component"] != "common" {
				t.Errorf("workflow ClusterRole component label = %q, want %q", workflowClusterRole.Labels["app.kubernetes.io/component"], "common")
			}
			assertPolicyRule(t, workflowClusterRole.Rules, "argoproj.io", "workflowtaskresults", []string{"create", "patch"})

			roleBinding, err := client.RbacV1().RoleBindings(tt.namespace).Get(context.Background(), bootstrap.RoleBindingName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher RoleBinding: %v", err)
			}
			if roleBinding.RoleRef.Kind != "ClusterRole" || roleBinding.RoleRef.Name != bootstrap.ClusterRoleName {
				t.Errorf("RoleRef = %+v, want ClusterRole %q", roleBinding.RoleRef, bootstrap.ClusterRoleName)
			}
			if len(roleBinding.Subjects) != 1 {
				t.Fatalf("got %d subjects, want 1", len(roleBinding.Subjects))
			}
			subject := roleBinding.Subjects[0]
			if subject.Kind != rbacv1.ServiceAccountKind || subject.Name != bootstrap.ServiceAccountName || subject.Namespace != tt.namespace {
				t.Errorf("Subject = %+v, want ServiceAccount %q in %q", subject, bootstrap.ServiceAccountName, tt.namespace)
			}

			deployment, err := client.AppsV1().Deployments(tt.namespace).Get(context.Background(), bootstrap.DeploymentName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher Deployment: %v", err)
			}
			if deployment.Spec.Template.Spec.ServiceAccountName != bootstrap.ServiceAccountName {
				t.Errorf("Deployment ServiceAccountName = %q, want %q", deployment.Spec.Template.Spec.ServiceAccountName, bootstrap.ServiceAccountName)
			}
		})
	}
}

type bootstrapClusterConfig struct {
	NATS struct {
		URL    string `yaml:"url"`
		Secret string `yaml:"secret"`
		Auth   string `yaml:"auth"`
		TLS    bool   `yaml:"tls"`
		Stream string `yaml:"stream"`
	} `yaml:"nats"`
	Limits struct {
		NATSPayload      string `yaml:"natsPayload"`
		DispatchAttempts int    `yaml:"dispatchAttempts"`
		DispatchTimeout  string `yaml:"dispatchTimeout"`
		WorkflowTTL      string `yaml:"workflowTTL"`
	} `yaml:"limits"`
}

func TestBootstrapCreatesSharedResources(t *testing.T) {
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
				Data: map[string][]byte{
					"username": []byte("octoba"),
					"password": []byte("secret"),
					"ca.crt":   []byte("ca"),
				},
			}
			client := fake.NewSimpleClientset(secret)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: 1048576}, nil
			}
			options := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://nats.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "octoba",
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			}

			if err := bootstrapClusterWith(context.Background(), client, connect, options); err != nil {
				t.Fatalf("bootstrapClusterWith() error = %v", err)
			}

			configMap, err := client.CoreV1().ConfigMaps(tt.namespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get cluster ConfigMap: %v", err)
			}
			assertBootstrapLabels(t, configMap.Labels)
			config := decodeBootstrapClusterConfig(t, configMap)
			if config.NATS.URL != options.NATSURL {
				t.Errorf("nats.url = %q, want %q", config.NATS.URL, options.NATSURL)
			}
			if config.NATS.Secret != options.NATSSecret {
				t.Errorf("nats.secret = %q, want %q", config.NATS.Secret, options.NATSSecret)
			}
			if config.NATS.Auth != "basic" {
				t.Errorf("nats.auth = %q, want basic", config.NATS.Auth)
			}
			if !config.NATS.TLS {
				t.Error("nats.tls = false, want true")
			}
			if config.NATS.Stream != options.NATSStream {
				t.Errorf("nats.stream = %q, want %q", config.NATS.Stream, options.NATSStream)
			}
			assertBootstrapLimits(t, config, options, "1Mi")

			deployment, err := client.AppsV1().Deployments(tt.namespace).Get(context.Background(), bootstrap.DeploymentName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher Deployment: %v", err)
			}
			assertBootstrapLabels(t, deployment.Labels)
			if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
				t.Errorf("Deployment replicas = %v, want 1", deployment.Spec.Replicas)
			}
			if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
				t.Errorf("Deployment strategy = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
			}
			if len(deployment.Spec.Template.Spec.Containers) != 1 {
				t.Fatalf("got %d containers, want 1", len(deployment.Spec.Template.Spec.Containers))
			}
			container := deployment.Spec.Template.Spec.Containers[0]
			if container.Image != "ghcr.io/zon/octoba:1.0.0" {
				t.Errorf("container image = %q, want %q", container.Image, "ghcr.io/zon/octoba:1.0.0")
			}
			if strings.Join(container.Command, " ") != "octoba dispatcher" {
				t.Errorf("container command = %v, want octoba dispatcher", container.Command)
			}
			assertDispatcherNATSMount(t, deployment, options.NATSSecret)
			env := make(map[string]string, len(container.Env))
			for _, variable := range container.Env {
				env[variable.Name] = variable.Value
			}
			for name, want := range map[string]string{
				bootstrap.EnvNATSURL:          options.NATSURL,
				bootstrap.EnvNATSSecret:       options.NATSSecret,
				bootstrap.EnvNATSAuth:         "basic",
				bootstrap.EnvNATSTLS:          "true",
				bootstrap.EnvNATSStream:       options.NATSStream,
				bootstrap.EnvNATSMaxPayload:   "1Mi",
				bootstrap.EnvDispatchAttempts: "5",
				bootstrap.EnvDispatchTimeout:  "1h",
				bootstrap.EnvWorkflowTTL:      "168h",
			} {
				if env[name] != want {
					t.Errorf("environment %s = %q, want %q", name, env[name], want)
				}
			}

			serviceAccount, err := client.CoreV1().ServiceAccounts(tt.namespace).Get(context.Background(), bootstrap.ServiceAccountName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher ServiceAccount: %v", err)
			}
			if serviceAccount.Namespace != tt.namespace {
				t.Errorf("ServiceAccount namespace = %q, want %q", serviceAccount.Namespace, tt.namespace)
			}
			assertBootstrapLabels(t, serviceAccount.Labels)

			clusterRole, err := client.RbacV1().ClusterRoles().Get(context.Background(), bootstrap.ClusterRoleName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher ClusterRole: %v", err)
			}
			assertBootstrapLabels(t, clusterRole.Labels)

			roleBinding, err := client.RbacV1().RoleBindings(tt.namespace).Get(context.Background(), bootstrap.RoleBindingName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher RoleBinding: %v", err)
			}
			if roleBinding.Namespace != tt.namespace {
				t.Errorf("RoleBinding namespace = %q, want %q", roleBinding.Namespace, tt.namespace)
			}
			assertBootstrapLabels(t, roleBinding.Labels)
		})
	}
}

func TestBootstrapRerunUpdatesSharedResources(t *testing.T) {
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
			unmanagedConfigMap := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "unmanaged",
					Namespace: tt.namespace,
					Labels:    map[string]string{"owner": "someone-else"},
				},
				Data: map[string]string{"keep": "me"},
			}
			unmanagedServiceAccount := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "unmanaged",
					Namespace: tt.namespace,
					Labels:    map[string]string{"owner": "someone-else"},
				},
			}
			client := fake.NewSimpleClientset(secret, unmanagedConfigMap, unmanagedServiceAccount)
			connect := func(bootstrap.Connection, *corev1.Secret) (bootstrap.NATSClient, error) {
				return &cliFakeNATS{version: "2.10.0", stream: validStream(), maxPayload: 1048576}, nil
			}

			first := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://old.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "old",
				NATSMaxPayload:   quantity("512k"),
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "1.0.0",
			}
			if err := bootstrapClusterWith(context.Background(), client, connect, first); err != nil {
				t.Fatalf("first bootstrapClusterWith() error = %v", err)
			}
			configMap, err := client.CoreV1().ConfigMaps(tt.namespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get cluster ConfigMap: %v", err)
			}
			before := decodeBootstrapClusterConfig(t, configMap)
			if before.NATS.URL != first.NATSURL || before.NATS.Stream != first.NATSStream {
				t.Fatalf("first bootstrap config = %+v, want URL %q and stream %q", before, first.NATSURL, first.NATSStream)
			}

			second := bootstrapOptions{
				Namespace:        tt.namespace,
				NATSURL:          "nats://new.octoba.svc:4222",
				NATSSecret:       "nats",
				NATSStream:       "new",
				NATSMaxPayload:   quantity("2M"),
				DispatchAttempts: 3,
				DispatchTimeout:  30 * time.Minute,
				WorkflowTTL:      24 * time.Hour,
				ImageRepository:  "ghcr.io/zon/octoba",
				ImageTag:         "2.0.0",
			}
			if err := bootstrapClusterWith(context.Background(), client, connect, second); err != nil {
				t.Fatalf("second bootstrapClusterWith() error = %v", err)
			}

			configMap, err = client.CoreV1().ConfigMaps(tt.namespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get cluster ConfigMap: %v", err)
			}
			assertBootstrapLabels(t, configMap.Labels)
			config := decodeBootstrapClusterConfig(t, configMap)
			if config.NATS.URL != second.NATSURL {
				t.Errorf("nats.url = %q, want %q", config.NATS.URL, second.NATSURL)
			}
			if config.NATS.Stream != second.NATSStream {
				t.Errorf("nats.stream = %q, want %q", config.NATS.Stream, second.NATSStream)
			}
			assertBootstrapLimits(t, config, second, "1Mi")

			deployment, err := client.AppsV1().Deployments(tt.namespace).Get(context.Background(), bootstrap.DeploymentName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get dispatcher Deployment: %v", err)
			}
			if len(deployment.Spec.Template.Spec.Containers) != 1 {
				t.Fatalf("got %d containers, want 1", len(deployment.Spec.Template.Spec.Containers))
			}
			container := deployment.Spec.Template.Spec.Containers[0]
			if container.Image != "ghcr.io/zon/octoba:2.0.0" {
				t.Errorf("container image = %q, want %q", container.Image, "ghcr.io/zon/octoba:2.0.0")
			}
			env := make(map[string]string, len(container.Env))
			for _, variable := range container.Env {
				env[variable.Name] = variable.Value
			}
			for name, want := range map[string]string{
				bootstrap.EnvNATSURL:          second.NATSURL,
				bootstrap.EnvNATSStream:       second.NATSStream,
				bootstrap.EnvNATSMaxPayload:   "1Mi",
				bootstrap.EnvDispatchAttempts: "3",
				bootstrap.EnvDispatchTimeout:  "30m",
				bootstrap.EnvWorkflowTTL:      "24h",
			} {
				if env[name] != want {
					t.Errorf("environment %s = %q, want %q", name, env[name], want)
				}
			}

			gotConfigMap, err := client.CoreV1().ConfigMaps(tt.namespace).Get(context.Background(), "unmanaged", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get unmanaged ConfigMap: %v", err)
			}
			if gotConfigMap.Data["keep"] != "me" || gotConfigMap.Labels["owner"] != "someone-else" {
				t.Errorf("unmanaged ConfigMap changed: %+v", gotConfigMap)
			}
			gotServiceAccount, err := client.CoreV1().ServiceAccounts(tt.namespace).Get(context.Background(), "unmanaged", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get unmanaged ServiceAccount: %v", err)
			}
			if gotServiceAccount.Labels["owner"] != "someone-else" {
				t.Errorf("unmanaged ServiceAccount changed: %+v", gotServiceAccount)
			}
		})
	}
}

func decodeBootstrapClusterConfig(t *testing.T, configMap *corev1.ConfigMap) bootstrapClusterConfig {
	t.Helper()

	var config bootstrapClusterConfig
	if err := yaml.Unmarshal([]byte(configMap.Data[bootstrap.ConfigMapKey]), &config); err != nil {
		t.Fatalf("decode %s: %v", bootstrap.ConfigMapKey, err)
	}
	return config
}

func assertBootstrapLimits(t *testing.T, config bootstrapClusterConfig, options bootstrapOptions, wantPayload string) {
	t.Helper()

	gotPayload, err := resource.ParseQuantity(config.Limits.NATSPayload)
	if err != nil {
		t.Fatalf("parse limits.natsPayload %q: %v", config.Limits.NATSPayload, err)
	}
	want := resource.MustParse(wantPayload)
	if gotPayload.Cmp(want) != 0 {
		t.Errorf("limits.natsPayload = %s, want %s", gotPayload.String(), want.String())
	}
	if config.Limits.DispatchAttempts != options.DispatchAttempts {
		t.Errorf("limits.dispatchAttempts = %d, want %d", config.Limits.DispatchAttempts, options.DispatchAttempts)
	}
	gotTimeout, err := time.ParseDuration(config.Limits.DispatchTimeout)
	if err != nil {
		t.Fatalf("parse limits.dispatchTimeout %q: %v", config.Limits.DispatchTimeout, err)
	}
	if gotTimeout != options.DispatchTimeout {
		t.Errorf("limits.dispatchTimeout = %s, want %s", gotTimeout, options.DispatchTimeout)
	}
	gotTTL, err := time.ParseDuration(config.Limits.WorkflowTTL)
	if err != nil {
		t.Fatalf("parse limits.workflowTTL %q: %v", config.Limits.WorkflowTTL, err)
	}
	if gotTTL != options.WorkflowTTL {
		t.Errorf("limits.workflowTTL = %s, want %s", gotTTL, options.WorkflowTTL)
	}
}

func assertDispatcherNATSMount(t *testing.T, deployment *appsv1.Deployment, secretName string) {
	t.Helper()

	podSpec := deployment.Spec.Template.Spec
	var volume *corev1.Volume
	for index := range podSpec.Volumes {
		if podSpec.Volumes[index].Name == bootstrap.NATSSecretVolumeName {
			volume = &podSpec.Volumes[index]
			break
		}
	}
	if volume == nil {
		t.Fatalf("Deployment has no %q volume", bootstrap.NATSSecretVolumeName)
	}
	if volume.Secret == nil || volume.Secret.SecretName != secretName {
		t.Errorf("volume %s = %+v, want Secret %q", bootstrap.NATSSecretVolumeName, volume.VolumeSource, secretName)
	}

	for _, container := range podSpec.Containers {
		for _, mount := range container.VolumeMounts {
			if mount.Name != bootstrap.NATSSecretVolumeName {
				continue
			}
			if mount.MountPath != bootstrap.NATSSecretMountPath {
				t.Errorf("mount path = %q, want %q", mount.MountPath, bootstrap.NATSSecretMountPath)
			}
			if !mount.ReadOnly {
				t.Error("NATS Secret mount is not read-only")
			}
			return
		}
	}
	t.Fatalf("container has no %q volume mount", bootstrap.NATSSecretVolumeName)
}

func assertBootstrapLabels(t *testing.T, labels map[string]string) {
	t.Helper()

	if got := labels["app.kubernetes.io/managed-by"]; got != "Octoba" {
		t.Errorf("managed-by label = %q, want Octoba", got)
	}
	if got := labels["app.kubernetes.io/component"]; got != "common" {
		t.Errorf("component label = %q, want common", got)
	}
	for _, label := range []string{"app.kubernetes.io/part-of", "app.kubernetes.io/instance"} {
		if _, ok := labels[label]; ok {
			t.Errorf("resource has %q label, want none", label)
		}
	}
}

func assertPolicyRule(t *testing.T, rules []rbacv1.PolicyRule, apiGroup, resource string, wantVerbs []string) {
	t.Helper()

	for _, rule := range rules {
		if !stringIn(rule.APIGroups, apiGroup) || !stringIn(rule.Resources, resource) {
			continue
		}
		if len(rule.Verbs) != len(wantVerbs) {
			t.Fatalf("rule for %q %q verbs = %v, want %v", apiGroup, resource, rule.Verbs, wantVerbs)
		}
		for _, verb := range wantVerbs {
			if !stringIn(rule.Verbs, verb) {
				t.Errorf("rule for %q %q verbs = %v, missing %q", apiGroup, resource, rule.Verbs, verb)
			}
		}
		return
	}
	t.Fatalf("no rule for %q %q in %v", apiGroup, resource, rules)
}

func stringIn(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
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
	if !quantityEqual(got.NATSMaxPayload, want.NATSMaxPayload) {
		t.Errorf("NATSMaxPayload = %v, want %v", got.NATSMaxPayload, want.NATSMaxPayload)
	}
	if got.DispatchAttempts != want.DispatchAttempts {
		t.Errorf("DispatchAttempts = %d, want %d", got.DispatchAttempts, want.DispatchAttempts)
	}
	if got.DispatchTimeout != want.DispatchTimeout {
		t.Errorf("DispatchTimeout = %s, want %s", got.DispatchTimeout, want.DispatchTimeout)
	}
	if got.WorkflowTTL != want.WorkflowTTL {
		t.Errorf("WorkflowTTL = %s, want %s", got.WorkflowTTL, want.WorkflowTTL)
	}
	if got.ImageRepository != want.ImageRepository {
		t.Errorf("ImageRepository = %q, want %q", got.ImageRepository, want.ImageRepository)
	}
	if got.ImageTag != want.ImageTag {
		t.Errorf("ImageTag = %q, want %q", got.ImageTag, want.ImageTag)
	}
}

func quantity(value string) *resource.Quantity {
	parsed := resource.MustParse(value)
	return &parsed
}

func quantityEqual(got, want *resource.Quantity) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return got.Cmp(*want) == 0
}
