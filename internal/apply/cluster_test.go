package apply

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestLoadClusterConfig(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		configMap *corev1.ConfigMap
		want      *ClusterConfig
		wantErr   []string
	}{
		{
			name:      "complete config",
			namespace: "octoba",
			configMap: clusterConfigMap("octoba", `
repoNamespaces:
  - shop
  - billing
nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: basic
  tls: true
  stream: orders
limits:
  natsPayload: 1Mi
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 24h
`),
			want: &ClusterConfig{
				RepoNamespaces: []string{"shop", "billing"},
				NATS: NATSConfig{
					URL:    "nats://nats.octoba.svc:4222",
					Secret: "nats",
					Auth:   "basic",
					TLS:    true,
					Stream: "orders",
				},
				Limits: LimitsConfig{
					NATSPayload:      "1Mi",
					DispatchAttempts: 5,
					DispatchTimeout:  "1h",
					WorkflowTTL:      "24h",
				},
			},
		},
		{
			name:      "custom namespace",
			namespace: "flows",
			configMap: clusterConfigMap("flows", `
nats:
  url: nats://nats.flows.svc:4222
  stream: octoba
`),
			want: &ClusterConfig{
				NATS: NATSConfig{
					URL:    "nats://nats.flows.svc:4222",
					Stream: "octoba",
				},
			},
		},
		{
			name:      "missing config map",
			namespace: "octoba",
			wantErr:   []string{"cluster", "octoba"},
		},
		{
			name:      "missing key",
			namespace: "octoba",
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: "octoba"},
			},
			wantErr: []string{bootstrap.ConfigMapKey, "octoba"},
		},
		{
			name:      "invalid yaml",
			namespace: "octoba",
			configMap: clusterConfigMap("octoba", "nats: [unclosed\n"),
			wantErr:   []string{bootstrap.ConfigMapKey, "octoba"},
		},
		{
			name:      "missing url",
			namespace: "octoba",
			configMap: clusterConfigMap("octoba", "nats:\n  stream: octoba\n"),
			wantErr:   []string{"nats.url"},
		},
		{
			name:      "missing stream",
			namespace: "octoba",
			configMap: clusterConfigMap("octoba", "nats:\n  url: nats://nats.octoba.svc:4222\n"),
			wantErr:   []string{"nats.stream"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var objects []runtime.Object
			if tt.configMap != nil {
				objects = append(objects, tt.configMap)
			}
			client := fake.NewSimpleClientset(objects...)

			got, err := LoadClusterConfig(context.Background(), client.CoreV1().ConfigMaps(tt.namespace), tt.namespace)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("LoadClusterConfig() error = nil, want %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				if got != nil {
					t.Errorf("LoadClusterConfig() = %+v, want nil", got)
				}
				return
			}

			if err != nil {
				t.Fatalf("LoadClusterConfig() error = %v", err)
			}
			if !reflect.DeepEqual(got.RepoNamespaces, tt.want.RepoNamespaces) {
				t.Errorf("RepoNamespaces = %v, want %v", got.RepoNamespaces, tt.want.RepoNamespaces)
			}
			if got.NATS != tt.want.NATS {
				t.Errorf("NATS = %+v, want %+v", got.NATS, tt.want.NATS)
			}
			if got.Limits != tt.want.Limits {
				t.Errorf("Limits = %+v, want %+v", got.Limits, tt.want.Limits)
			}
		})
	}
}

func TestClusterConfigValidateConfigNamespaces(t *testing.T) {
	tests := []struct {
		name       string
		namespaces []string
		configs    []*config.Config
		wantErr    []string
	}{
		{
			name:       "allowed namespace",
			namespaces: []string{"orders", "billing"},
			configs:    []*config.Config{{Namespace: "orders"}},
		},
		{
			name:       "disallowed namespace",
			namespaces: []string{"orders"},
			configs:    []*config.Config{{Namespace: "billing"}},
			wantErr:    []string{"billing", "repoNamespaces"},
		},
		{
			name:    "empty list",
			configs: []*config.Config{{Namespace: "orders"}},
			wantErr: []string{"orders", "repoNamespaces"},
		},
		{
			name:       "empty set",
			namespaces: []string{"orders"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := &ClusterConfig{RepoNamespaces: tt.namespaces}
			set := &config.Set{Configs: tt.configs}

			err := cluster.ValidateConfigNamespaces(set)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("ValidateConfigNamespaces() error = nil, want %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateConfigNamespaces() error = %v", err)
			}
		})
	}
}

func TestClusterConfigWorkflowTTL(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr string
	}{
		{name: "configured", value: "24h", want: 24 * time.Hour},
		{name: "default", value: "", want: config.DefaultWorkflowTTL},
		{name: "invalid", value: "soon", wantErr: "limits.workflowTTL"},
		{name: "zero", value: "0s", wantErr: "limits.workflowTTL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := ClusterConfig{Limits: LimitsConfig{WorkflowTTL: tt.value}}

			got, err := config.WorkflowTTL()

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("WorkflowTTL() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("WorkflowTTL() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("WorkflowTTL() = %s, want %s", got, tt.want)
			}
		})
	}
}

func clusterConfigMap(namespace, data string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: namespace},
		Data:       map[string]string{bootstrap.ConfigMapKey: data},
	}
}
