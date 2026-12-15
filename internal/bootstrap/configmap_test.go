package bootstrap

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

type renderedClusterConfig struct {
	RepoNamespaces []string `yaml:"repoNamespaces"`
	NATS           struct {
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

func TestRenderConfigMap(t *testing.T) {
	payload := resource.MustParse("1Mi")

	tests := []struct {
		name           string
		namespace      string
		repoNamespaces []string
		connection     Connection
		stream         string
		limits         Limits
	}{
		{
			name:           "basic connection",
			namespace:      "octoba",
			repoNamespaces: []string{"shop"},
			connection: Connection{
				URL:    "nats://nats.octoba.svc:4222",
				Secret: "nats",
				Auth:   AuthBasic,
			},
			stream: "octoba",
			limits: Limits{
				NATSPayload:      &payload,
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
			},
		},
		{
			name:           "token with TLS in another namespace",
			namespace:      "flows",
			repoNamespaces: []string{"shop", "billing"},
			connection: Connection{
				URL:    "nats://nats.flows.svc:4222",
				Secret: "credentials",
				Auth:   AuthToken,
				TLS:    true,
			},
			stream: "orders",
			limits: Limits{
				NATSPayload:      &payload,
				DispatchAttempts: 3,
				DispatchTimeout:  30 * time.Minute,
				WorkflowTTL:      24 * time.Hour,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configMap, err := RenderConfigMap(tt.namespace, tt.repoNamespaces, tt.connection, tt.stream, tt.limits)
			if err != nil {
				t.Fatalf("RenderConfigMap() error = %v", err)
			}

			if configMap.Name != "cluster" {
				t.Errorf("Name = %q, want %q", configMap.Name, "cluster")
			}
			if configMap.Namespace != tt.namespace {
				t.Errorf("Namespace = %q, want %q", configMap.Namespace, tt.namespace)
			}
			if got := configMap.Labels["app.kubernetes.io/managed-by"]; got != "Octoba" {
				t.Errorf("managed-by label = %q, want %q", got, "Octoba")
			}
			if got := configMap.Labels["app.kubernetes.io/component"]; got != "common" {
				t.Errorf("component label = %q, want %q", got, "common")
			}
			for _, label := range []string{"app.kubernetes.io/part-of", "app.kubernetes.io/instance"} {
				if _, ok := configMap.Labels[label]; ok {
					t.Errorf("ConfigMap has %q label, want none", label)
				}
			}

			data, ok := configMap.Data["cluster.yaml"]
			if !ok {
				t.Fatalf("Data has no cluster.yaml key: %v", configMap.Data)
			}
			var config renderedClusterConfig
			if err := yaml.Unmarshal([]byte(data), &config); err != nil {
				t.Fatalf("decode cluster.yaml: %v\n%s", err, data)
			}

			if !reflect.DeepEqual(config.RepoNamespaces, tt.repoNamespaces) {
				t.Errorf("repoNamespaces = %v, want %v", config.RepoNamespaces, tt.repoNamespaces)
			}
			if config.NATS.URL != tt.connection.URL {
				t.Errorf("nats.url = %q, want %q", config.NATS.URL, tt.connection.URL)
			}
			if config.NATS.Secret != tt.connection.Secret {
				t.Errorf("nats.secret = %q, want %q", config.NATS.Secret, tt.connection.Secret)
			}
			if config.NATS.Auth != string(tt.connection.Auth) {
				t.Errorf("nats.auth = %q, want %q", config.NATS.Auth, tt.connection.Auth)
			}
			if config.NATS.TLS != tt.connection.TLS {
				t.Errorf("nats.tls = %v, want %v", config.NATS.TLS, tt.connection.TLS)
			}
			if config.NATS.Stream != tt.stream {
				t.Errorf("nats.stream = %q, want %q", config.NATS.Stream, tt.stream)
			}

			gotPayload, err := resource.ParseQuantity(config.Limits.NATSPayload)
			if err != nil {
				t.Fatalf("parse limits.natsPayload %q: %v", config.Limits.NATSPayload, err)
			}
			if gotPayload.Cmp(*tt.limits.NATSPayload) != 0 {
				t.Errorf("limits.natsPayload = %s, want %s", gotPayload.String(), tt.limits.NATSPayload.String())
			}
			if config.Limits.DispatchAttempts != tt.limits.DispatchAttempts {
				t.Errorf("limits.dispatchAttempts = %d, want %d", config.Limits.DispatchAttempts, tt.limits.DispatchAttempts)
			}
			gotTimeout, err := time.ParseDuration(config.Limits.DispatchTimeout)
			if err != nil {
				t.Fatalf("parse limits.dispatchTimeout %q: %v", config.Limits.DispatchTimeout, err)
			}
			if gotTimeout != tt.limits.DispatchTimeout {
				t.Errorf("limits.dispatchTimeout = %s, want %s", gotTimeout, tt.limits.DispatchTimeout)
			}
			gotTTL, err := time.ParseDuration(config.Limits.WorkflowTTL)
			if err != nil {
				t.Fatalf("parse limits.workflowTTL %q: %v", config.Limits.WorkflowTTL, err)
			}
			if gotTTL != tt.limits.WorkflowTTL {
				t.Errorf("limits.workflowTTL = %s, want %s", gotTTL, tt.limits.WorkflowTTL)
			}
		})
	}
}

func TestRenderConfigMapRejectsInvalidPayload(t *testing.T) {
	zero := resource.MustParse("0")
	negative := resource.MustParse("-1Mi")

	tests := []struct {
		name      string
		payload   *resource.Quantity
		wantError string
	}{
		{name: "missing payload", wantError: "required"},
		{name: "zero payload", payload: &zero, wantError: "positive"},
		{name: "negative payload", payload: &negative, wantError: "positive"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := RenderConfigMap("octoba", []string{"shop"}, Connection{}, "octoba", Limits{NATSPayload: tt.payload})
			if err == nil {
				t.Fatal("RenderConfigMap() error = nil, want an error")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("RenderConfigMap() error = %q, want it to contain %q", err, tt.wantError)
			}
		})
	}
}

func TestApplyConfigMap(t *testing.T) {
	payload := resource.MustParse("1Mi")
	connection := Connection{
		URL:    "nats://nats.octoba.svc:4222",
		Secret: "nats",
		Auth:   AuthBasic,
	}
	limits := Limits{
		NATSPayload:      &payload,
		DispatchAttempts: 5,
		DispatchTimeout:  time.Hour,
		WorkflowTTL:      168 * time.Hour,
	}

	tests := []struct {
		name             string
		existing         []*corev1.ConfigMap
		wantLabels       map[string]string
		wantAnnotations  map[string]string
		wantExtraDataKey string
	}{
		{
			name: "creates a missing ConfigMap",
			wantLabels: map[string]string{
				"app.kubernetes.io/managed-by": "Octoba",
				"app.kubernetes.io/component":  "common",
			},
		},
		{
			name: "preserves existing metadata and extra data",
			existing: []*corev1.ConfigMap{{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "cluster",
					Namespace: "octoba",
					Labels: map[string]string{
						"app.kubernetes.io/managed-by": "Helm",
						"app.kubernetes.io/component":  "old",
						"custom":                       "label",
					},
					Annotations: map[string]string{
						"meta.helm.sh/release-name":      "octoba",
						"meta.helm.sh/release-namespace": "octoba",
					},
				},
				Data: map[string]string{"cluster.yaml": "old", "extra": "keep"},
			}},
			wantLabels: map[string]string{
				"app.kubernetes.io/managed-by": "Helm",
				"app.kubernetes.io/component":  "old",
				"custom":                       "label",
			},
			wantAnnotations: map[string]string{
				"meta.helm.sh/release-name":      "octoba",
				"meta.helm.sh/release-namespace": "octoba",
			},
			wantExtraDataKey: "keep",
		},
		{
			name: "adds missing labels",
			existing: []*corev1.ConfigMap{{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "cluster",
					Namespace: "octoba",
					Labels:    map[string]string{"custom": "label"},
				},
				Data: map[string]string{"cluster.yaml": "old"},
			}},
			wantLabels: map[string]string{
				"app.kubernetes.io/managed-by": "Octoba",
				"app.kubernetes.io/component":  "common",
				"custom":                       "label",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			for _, configMap := range tt.existing {
				if _, err := client.CoreV1().ConfigMaps(configMap.Namespace).Create(context.Background(), configMap, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed ConfigMap: %v", err)
				}
			}
			desired, err := RenderConfigMap("octoba", []string{"shop"}, connection, "octoba", limits)
			if err != nil {
				t.Fatalf("RenderConfigMap() error = %v", err)
			}
			original := desired.DeepCopy()

			if err := ApplyConfigMap(context.Background(), client.CoreV1().ConfigMaps("octoba"), desired); err != nil {
				t.Fatalf("ApplyConfigMap() error = %v", err)
			}
			if !reflect.DeepEqual(desired, original) {
				t.Errorf("ApplyConfigMap() mutated desired: got %#v, want %#v", desired, original)
			}

			got, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), "cluster", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get ConfigMap: %v", err)
			}
			var config renderedClusterConfig
			if err := yaml.Unmarshal([]byte(got.Data["cluster.yaml"]), &config); err != nil {
				t.Fatalf("decode cluster.yaml: %v", err)
			}
			if !reflect.DeepEqual(config.RepoNamespaces, []string{"shop"}) {
				t.Errorf("repoNamespaces = %v, want %v", config.RepoNamespaces, []string{"shop"})
			}
			if config.NATS.URL != connection.URL {
				t.Errorf("nats.url = %q, want %q", config.NATS.URL, connection.URL)
			}
			if !reflect.DeepEqual(got.Labels, tt.wantLabels) {
				t.Errorf("Labels = %v, want %v", got.Labels, tt.wantLabels)
			}
			if !reflect.DeepEqual(got.Annotations, tt.wantAnnotations) {
				t.Errorf("Annotations = %v, want %v", got.Annotations, tt.wantAnnotations)
			}
			if tt.wantExtraDataKey != "" && got.Data["extra"] != tt.wantExtraDataKey {
				t.Errorf("Data[extra] = %q, want %q", got.Data["extra"], tt.wantExtraDataKey)
			}

			list, err := client.CoreV1().ConfigMaps("octoba").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list ConfigMaps: %v", err)
			}
			if len(list.Items) != 1 {
				t.Errorf("got %d ConfigMaps, want 1", len(list.Items))
			}
		})
	}
}

func TestApplyConfigMapSkipsUnchanged(t *testing.T) {
	payload := resource.MustParse("1Mi")
	desired, err := RenderConfigMap("octoba", []string{"shop"}, Connection{
		URL:    "nats://nats.octoba.svc:4222",
		Secret: "nats",
		Auth:   AuthBasic,
	}, "octoba", Limits{
		NATSPayload:      &payload,
		DispatchAttempts: 5,
		DispatchTimeout:  time.Hour,
		WorkflowTTL:      168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("RenderConfigMap() error = %v", err)
	}

	client := fake.NewSimpleClientset(desired.DeepCopy())
	client.ClearActions()

	if err := ApplyConfigMap(context.Background(), client.CoreV1().ConfigMaps("octoba"), desired); err != nil {
		t.Fatalf("ApplyConfigMap() error = %v", err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Errorf("ApplyConfigMap() action = %s %s, want get only", action.GetVerb(), action.GetResource().Resource)
		}
	}
}

func TestApplyConfigMapRetries(t *testing.T) {
	payload := resource.MustParse("1Mi")
	connection := Connection{
		URL:    "nats://nats.octoba.svc:4222",
		Secret: "nats",
		Auth:   AuthBasic,
	}
	limits := Limits{
		NATSPayload:      &payload,
		DispatchAttempts: 5,
		DispatchTimeout:  time.Hour,
		WorkflowTTL:      168 * time.Hour,
	}

	t.Run("create after AlreadyExists", func(t *testing.T) {
		existing := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "octoba"},
			Data:       map[string]string{"cluster.yaml": "old"},
		}
		client := fake.NewSimpleClientset()
		var creates atomic.Int32
		client.PrependReactor("create", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
			if creates.Add(1) == 1 {
				if err := client.Tracker().Add(existing.DeepCopy()); err != nil {
					return true, nil, err
				}
				return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, "cluster")
			}
			return false, nil, nil
		})

		desired, err := RenderConfigMap("octoba", []string{"shop"}, connection, "octoba", limits)
		if err != nil {
			t.Fatalf("RenderConfigMap() error = %v", err)
		}
		if err := ApplyConfigMap(context.Background(), client.CoreV1().ConfigMaps("octoba"), desired); err != nil {
			t.Fatalf("ApplyConfigMap() error = %v", err)
		}
		if got := creates.Load(); got != 1 {
			t.Errorf("create calls = %d, want 1", got)
		}
		assertConfigMapURL(t, client, connection.URL)
	})

	t.Run("update after Conflict", func(t *testing.T) {
		existing := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "octoba"},
			Data:       map[string]string{"cluster.yaml": "old"},
		}
		client := fake.NewSimpleClientset(existing)
		var updates atomic.Int32
		client.PrependReactor("update", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
			if updates.Add(1) == 1 {
				return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "cluster", fmt.Errorf("conflict"))
			}
			return false, nil, nil
		})

		desired, err := RenderConfigMap("octoba", []string{"shop"}, connection, "octoba", limits)
		if err != nil {
			t.Fatalf("RenderConfigMap() error = %v", err)
		}
		if err := ApplyConfigMap(context.Background(), client.CoreV1().ConfigMaps("octoba"), desired); err != nil {
			t.Fatalf("ApplyConfigMap() error = %v", err)
		}
		if got := updates.Load(); got != 2 {
			t.Errorf("update calls = %d, want 2", got)
		}
		assertConfigMapURL(t, client, connection.URL)
	})
}

func assertConfigMapURL(t *testing.T, client *fake.Clientset, want string) {
	t.Helper()

	got, err := client.CoreV1().ConfigMaps("octoba").Get(context.Background(), "cluster", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get ConfigMap: %v", err)
	}
	var config renderedClusterConfig
	if err := yaml.Unmarshal([]byte(got.Data["cluster.yaml"]), &config); err != nil {
		t.Fatalf("decode cluster.yaml: %v", err)
	}
	if config.NATS.URL != want {
		t.Errorf("nats.url = %q, want %q", config.NATS.URL, want)
	}
}

func TestPayloadLimit(t *testing.T) {
	quantity := func(value string) *resource.Quantity {
		parsed := resource.MustParse(value)
		return &parsed
	}

	tests := []struct {
		name      string
		serverMax int64
		requested *resource.Quantity
		want      string
	}{
		{
			name:      "defaults to the server maximum",
			serverMax: 1048576,
			want:      "1Mi",
		},
		{
			name:      "uses the lower requested payload",
			serverMax: 1048576,
			requested: quantity("512k"),
			want:      "512k",
		},
		{
			name:      "caps the payload at the server maximum",
			serverMax: 1048576,
			requested: quantity("2M"),
			want:      "1Mi",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PayloadLimit(&fakeNATS{maxPayload: tt.serverMax}, tt.requested)
			if got == nil {
				t.Fatal("PayloadLimit() = nil, want a quantity")
			}
			if got.String() != tt.want {
				t.Errorf("PayloadLimit() = %s, want %s", got.String(), tt.want)
			}
		})
	}
}
