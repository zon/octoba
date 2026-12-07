//go:build integration

package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

var (
	integrationClient  kubernetes.Interface
	integrationServer  *natsserver.Server
	integrationNATSURL string
	integrationNames   atomic.Uint64
)

func TestMain(m *testing.M) {
	testEnv := &envtest.Environment{}
	config, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start envtest: %v\nSet KUBEBUILDER_ASSETS to the envtest binaries.\n", err)
		os.Exit(1)
	}

	integrationClient, err = kubernetes.NewForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create Kubernetes client: %v\n", err)
		_ = testEnv.Stop()
		os.Exit(1)
	}

	storeDir, err := os.MkdirTemp("", "octoba-nats-")
	if err == nil {
		integrationServer, integrationNATSURL, err = startIntegrationNATS(storeDir)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "start NATS server: %v\n", err)
		_ = testEnv.Stop()
		_ = os.RemoveAll(storeDir)
		os.Exit(1)
	}

	code := m.Run()

	integrationServer.Shutdown()
	_ = os.RemoveAll(storeDir)
	if err := testEnv.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop envtest: %v\n", err)
	}
	os.Exit(code)
}

func TestBootstrapIntegration(t *testing.T) {
	t.Run("valid resources", func(t *testing.T) {
		namespace := createIntegrationNamespace(t)
		seedIntegrationResources(t, namespace)
		stream := createIntegrationStream(t, integrationStreamConfig())
		createIntegrationSecret(t, namespace, map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		})
		options := integrationBootstrapOptions(namespace, stream)

		if err := bootstrapCluster(context.Background(), integrationClient, options); err != nil {
			t.Fatalf("bootstrapCluster() error = %v", err)
		}

		assertIntegrationResourcesUnchanged(t, namespace)
	})

	t.Run("rejected resources", func(t *testing.T) {
		tests := []struct {
			name     string
			secret   map[string][]byte
			stream   *nats.StreamConfig
			override *nats.StreamConfig
			wantErr  []string
		}{
			{
				name:    "missing secret",
				stream:  streamConfigPointer(integrationStreamConfig()),
				wantErr: []string{"NATS Secret", "nats"},
			},
			{
				name: "conflicting auth methods",
				secret: map[string][]byte{
					"username": []byte("octoba"),
					"password": []byte("secret"),
					"token":    []byte("secret"),
				},
				stream:  streamConfigPointer(integrationStreamConfig()),
				wantErr: []string{"multiple auth methods", "basic", "token"},
			},
			{
				name:    "incomplete basic auth",
				secret:  map[string][]byte{"username": []byte("octoba")},
				stream:  streamConfigPointer(integrationStreamConfig()),
				wantErr: []string{"basic", "password"},
			},
			{
				name:    "no auth method",
				secret:  map[string][]byte{"ca.crt": []byte("ca")},
				stream:  streamConfigPointer(integrationStreamConfig()),
				wantErr: []string{"no auth method"},
			},
			{
				name: "partial client certificate",
				secret: map[string][]byte{
					"token":   []byte("secret"),
					"ca.crt":  []byte("ca"),
					"tls.crt": []byte("cert"),
				},
				stream:  streamConfigPointer(integrationStreamConfig()),
				wantErr: []string{"tls.key"},
			},
			{
				name:    "missing stream",
				secret:  map[string][]byte{"token": []byte("secret")},
				wantErr: []string{"stream", "not found"},
			},
			{
				name:   "unsupported retention",
				secret: map[string][]byte{"token": []byte("secret")},
				stream: &nats.StreamConfig{
					Retention:  nats.InterestPolicy,
					MaxAge:     24 * time.Hour,
					Duplicates: 2 * time.Hour,
				},
				wantErr: []string{"retention"},
			},
			{
				name:   "max age does not cover the dispatch timeout",
				secret: map[string][]byte{"token": []byte("secret")},
				stream: &nats.StreamConfig{
					Retention:  nats.LimitsPolicy,
					MaxAge:     time.Hour,
					Duplicates: time.Hour,
				},
				wantErr: []string{"max_age", "dispatch timeout"},
			},
			{
				name:   "duplicate window is too short",
				secret: map[string][]byte{"token": []byte("secret")},
				stream: &nats.StreamConfig{
					Retention:  nats.LimitsPolicy,
					MaxAge:     24 * time.Hour,
					Duplicates: 30 * time.Minute,
				},
				wantErr: []string{"duplicate_window", "dispatch timeout"},
			},
			{
				name:   "duplicate window exceeds max age",
				secret: map[string][]byte{"token": []byte("secret")},
				stream: streamConfigPointer(integrationStreamConfig()),
				// NATS refuses to create this stream, so return the config that
				// bootstrap must reject after a real JetStream lookup.
				override: &nats.StreamConfig{
					Retention:  nats.LimitsPolicy,
					MaxAge:     2 * time.Hour,
					Duplicates: 3 * time.Hour,
				},
				wantErr: []string{"duplicate_window", "max_age"},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				namespace := createIntegrationNamespace(t)
				seedIntegrationResources(t, namespace)
				if tt.secret != nil {
					createIntegrationSecret(t, namespace, tt.secret)
				}

				stream := uniqueIntegrationName("missing")
				if tt.stream != nil {
					stream = createIntegrationStream(t, *tt.stream)
				}
				options := integrationBootstrapOptions(namespace, stream)

				connect := bootstrap.Connect
				if tt.override != nil {
					connect = integrationStreamOverride(*tt.override)
				}

				err := bootstrapClusterWith(context.Background(), integrationClient, connect, options)
				if err == nil {
					t.Fatalf("bootstrapClusterWith() error = nil, want error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}

				assertIntegrationResourcesUnchanged(t, namespace)
			})
		}
	})
}

func startIntegrationNATS(storeDir string) (*natsserver.Server, string, error) {
	options := &natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  storeDir,
		NoLog:     true,
		NoSigs:    true,
	}
	server, err := natsserver.NewServer(options)
	if err != nil {
		return nil, "", err
	}

	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		return nil, "", fmt.Errorf("server did not become ready")
	}
	return server, server.ClientURL(), nil
}

func integrationBootstrapOptions(namespace, stream string) bootstrapOptions {
	return bootstrapOptions{
		Namespace:       namespace,
		NATSURL:         integrationNATSURL,
		NATSSecret:      "nats",
		NATSStream:      stream,
		DispatchTimeout: time.Hour,
	}
}

func integrationStreamConfig() nats.StreamConfig {
	return nats.StreamConfig{
		Retention:  nats.LimitsPolicy,
		MaxAge:     24 * time.Hour,
		Duplicates: 2 * time.Hour,
	}
}

func streamConfigPointer(config nats.StreamConfig) *nats.StreamConfig {
	return &config
}

func createIntegrationNamespace(t *testing.T) string {
	t.Helper()

	name := uniqueIntegrationName("namespace")
	_, err := integrationClient.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create namespace %q: %v", name, err)
	}
	return name
}

func createIntegrationSecret(t *testing.T, namespace string, data map[string][]byte) {
	t.Helper()

	_, err := integrationClient.CoreV1().Secrets(namespace).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: namespace},
		Data:       data,
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create NATS Secret: %v", err)
	}
}

func createIntegrationStream(t *testing.T, config nats.StreamConfig) string {
	t.Helper()

	config.Name = uniqueIntegrationName("stream")
	config.Subjects = []string{config.Name + ".>"}

	connection, err := nats.Connect(integrationNATSURL)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	defer connection.Close()

	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	if _, err := jetstream.AddStream(&config); err != nil {
		t.Fatalf("add stream %q: %v", config.Name, err)
	}
	return config.Name
}

func integrationStreamOverride(config nats.StreamConfig) natsConnector {
	return func(connection bootstrap.Connection, secret *corev1.Secret) (bootstrap.NATSClient, error) {
		client, err := bootstrap.Connect(connection, secret)
		if err != nil {
			return nil, err
		}
		return &integrationStreamNATS{NATSClient: client, config: config}, nil
	}
}

type integrationStreamNATS struct {
	bootstrap.NATSClient
	config nats.StreamConfig
}

func (c *integrationStreamNATS) StreamInfo(string) (*nats.StreamInfo, error) {
	return &nats.StreamInfo{Config: c.config}, nil
}

func seedIntegrationResources(t *testing.T, namespace string) {
	t.Helper()

	client := integrationClient
	ctx := context.Background()

	if _, err := client.CoreV1().ConfigMaps(namespace).Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.ConfigMapName,
			Namespace: namespace,
			Labels:    map[string]string{"sentinel": "configmap"},
		},
		Data: map[string]string{bootstrap.ConfigMapKey: "sentinel"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed ConfigMap: %v", err)
	}

	if _, err := client.AppsV1().Deployments(namespace).Create(ctx, &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.DeploymentName,
			Namespace: namespace,
			Labels:    map[string]string{"sentinel": "deployment"},
		},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"sentinel": "pod"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"sentinel": "pod"}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  bootstrap.ContainerName,
						Image: "sentinel:image",
					}},
				},
			},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed Deployment: %v", err)
	}

	if _, err := client.CoreV1().ServiceAccounts(namespace).Create(ctx, &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.ServiceAccountName,
			Namespace: namespace,
			Labels:    map[string]string{"sentinel": "serviceaccount"},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed ServiceAccount: %v", err)
	}

	if _, err := client.RbacV1().RoleBindings(namespace).Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.RoleBindingName,
			Namespace: namespace,
			Labels:    map[string]string{"sentinel": "rolebinding"},
		},
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: bootstrap.ClusterRoleName},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      bootstrap.ServiceAccountName,
			Namespace: namespace,
		}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed RoleBinding: %v", err)
	}

	clusterRole := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{
		Name:   bootstrap.ClusterRoleName,
		Labels: map[string]string{"sentinel": "clusterrole"},
	}}
	if err := bootstrap.ApplyClusterRole(ctx, client.RbacV1().ClusterRoles(), clusterRole); err != nil {
		t.Fatalf("seed ClusterRole: %v", err)
	}
}

func assertIntegrationResourcesUnchanged(t *testing.T, namespace string) {
	t.Helper()

	client := integrationClient
	ctx := context.Background()

	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, bootstrap.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	if got := configMap.Data[bootstrap.ConfigMapKey]; got != "sentinel" {
		t.Errorf("ConfigMap %s = %q, want unchanged sentinel value", bootstrap.ConfigMapKey, got)
	}

	deployment, err := client.AppsV1().Deployments(namespace).Get(ctx, bootstrap.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher Deployment: %v", err)
	}
	if got := deployment.Spec.Template.Spec.Containers[0].Image; got != "sentinel:image" {
		t.Errorf("Deployment image = %q, want unchanged sentinel image", got)
	}

	serviceAccount, err := client.CoreV1().ServiceAccounts(namespace).Get(ctx, bootstrap.ServiceAccountName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ServiceAccount: %v", err)
	}
	if got := serviceAccount.Labels["sentinel"]; got != "serviceaccount" {
		t.Errorf("ServiceAccount sentinel label = %q, want unchanged", got)
	}

	clusterRole, err := client.RbacV1().ClusterRoles().Get(ctx, bootstrap.ClusterRoleName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ClusterRole: %v", err)
	}
	if got := clusterRole.Labels["sentinel"]; got != "clusterrole" {
		t.Errorf("ClusterRole sentinel label = %q, want unchanged", got)
	}

	roleBinding, err := client.RbacV1().RoleBindings(namespace).Get(ctx, bootstrap.RoleBindingName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher RoleBinding: %v", err)
	}
	if got := roleBinding.Labels["sentinel"]; got != "rolebinding" {
		t.Errorf("RoleBinding sentinel label = %q, want unchanged", got)
	}
}

func uniqueIntegrationName(prefix string) string {
	return fmt.Sprintf("it-%s-%d", prefix, integrationNames.Add(1))
}
