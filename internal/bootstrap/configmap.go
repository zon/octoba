package bootstrap

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	// ConfigMapName is the name of the cluster-wide config ConfigMap.
	ConfigMapName = "cluster"
	// ConfigMapKey is the key that holds the cluster config in the ConfigMap.
	ConfigMapKey = "cluster.yaml"
)

// Limits are the cluster-wide dispatch limits recorded in the cluster config.
type Limits struct {
	NATSPayload      *resource.Quantity
	DispatchAttempts int
	DispatchTimeout  time.Duration
	WorkflowTTL      time.Duration
}

type clusterConfig struct {
	NATS   clusterNATS   `yaml:"nats"`
	Limits clusterLimits `yaml:"limits"`
}

type clusterNATS struct {
	URL    string     `yaml:"url"`
	Secret string     `yaml:"secret"`
	Auth   AuthMethod `yaml:"auth"`
	TLS    bool       `yaml:"tls"`
	Stream string     `yaml:"stream"`
}

type clusterLimits struct {
	NATSPayload      string `yaml:"natsPayload"`
	DispatchAttempts int    `yaml:"dispatchAttempts"`
	DispatchTimeout  string `yaml:"dispatchTimeout"`
	WorkflowTTL      string `yaml:"workflowTTL"`
}

// RenderConfigMap builds the cluster ConfigMap from the connection and limits.
func RenderConfigMap(namespace string, connection Connection, stream string, limits Limits) (*corev1.ConfigMap, error) {
	if limits.NATSPayload == nil {
		return nil, fmt.Errorf("limits.natsPayload: required")
	}
	if limits.NATSPayload.Sign() <= 0 {
		return nil, fmt.Errorf("limits.natsPayload: must be positive")
	}

	data, err := yaml.Marshal(clusterConfig{
		NATS: clusterNATS{
			URL:    connection.URL,
			Secret: connection.Secret,
			Auth:   connection.Auth,
			TLS:    connection.TLS,
			Stream: stream,
		},
		Limits: clusterLimits{
			NATSPayload:      limits.NATSPayload.String(),
			DispatchAttempts: limits.DispatchAttempts,
			DispatchTimeout:  formatDuration(limits.DispatchTimeout),
			WorkflowTTL:      formatDuration(limits.WorkflowTTL),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal cluster config: %w", err)
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ConfigMapName,
			Namespace: namespace,
			Labels:    sharedLabels(),
		},
		Data: map[string]string{ConfigMapKey: string(data)},
	}, nil
}

// ApplyConfigMap creates or replaces a ConfigMap.
func ApplyConfigMap(ctx context.Context, configMaps typedcorev1.ConfigMapInterface, desired *corev1.ConfigMap) error {
	existing, err := configMaps.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get ConfigMap %q: %w", desired.Name, err)
		}
		if _, err := configMaps.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create ConfigMap %q: %w", desired.Name, err)
		}
		return nil
	}

	desired.ResourceVersion = existing.ResourceVersion
	if _, err := configMaps.Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update ConfigMap %q: %w", desired.Name, err)
	}
	return nil
}

// PayloadLimit returns the lower of the requested payload and the server maximum.
func PayloadLimit(client NATSClient, requested *resource.Quantity) *resource.Quantity {
	provider, ok := client.(interface{ MaxPayload() int64 })
	if !ok || provider.MaxPayload() <= 0 {
		return requested
	}

	server := resource.NewQuantity(provider.MaxPayload(), resource.BinarySI)
	if requested == nil || requested.Cmp(*server) > 0 {
		return server
	}
	return requested
}

func sharedLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "Octoba",
		"app.kubernetes.io/component":  "common",
	}
}

func formatDuration(duration time.Duration) string {
	value := duration.String()
	if strings.HasSuffix(value, "m0s") {
		value = strings.TrimSuffix(value, "m0s") + "m"
	}
	if strings.HasSuffix(value, "h0m") {
		value = strings.TrimSuffix(value, "h0m") + "h"
	}
	return value
}
