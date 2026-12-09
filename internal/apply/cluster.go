// Package apply plans and applies a repository's Kubernetes and NATS resources.
package apply

import (
	"context"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// ClusterConfig is the shared configuration written by octoba bootstrap.
type ClusterConfig struct {
	RepoNamespaces []string     `yaml:"repoNamespaces"`
	NATS           NATSConfig   `yaml:"nats"`
	Limits         LimitsConfig `yaml:"limits"`
}

// NATSConfig holds the NATS connection and stream settings.
type NATSConfig struct {
	URL    string               `yaml:"url"`
	Secret string               `yaml:"secret"`
	Auth   bootstrap.AuthMethod `yaml:"auth"`
	TLS    bool                 `yaml:"tls"`
	Stream string               `yaml:"stream"`
}

// LimitsConfig holds the cluster-wide dispatch and workflow limits.
type LimitsConfig struct {
	NATSPayload      string `yaml:"natsPayload"`
	DispatchAttempts int    `yaml:"dispatchAttempts"`
	DispatchTimeout  string `yaml:"dispatchTimeout"`
	WorkflowTTL      string `yaml:"workflowTTL"`
}

// LoadClusterConfig reads the cluster config from the Octoba namespace.
func LoadClusterConfig(ctx context.Context, source any, namespace string) (*ClusterConfig, error) {
	configMaps, err := configMapsFor(source, namespace)
	if err != nil {
		return nil, clusterConfigError(namespace, err)
	}

	configMap, err := configMaps.Get(ctx, bootstrap.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		return nil, clusterConfigError(namespace, err)
	}

	data, ok := configMap.Data[bootstrap.ConfigMapKey]
	if !ok {
		return nil, clusterConfigError(namespace, fmt.Errorf("missing key %q", bootstrap.ConfigMapKey))
	}

	var config ClusterConfig
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		return nil, clusterConfigError(namespace, fmt.Errorf("parse %s: %w", bootstrap.ConfigMapKey, err))
	}
	if err := config.validate(); err != nil {
		return nil, clusterConfigError(namespace, err)
	}
	return &config, nil
}

type configMapGetter interface {
	Get(ctx context.Context, name string, options metav1.GetOptions) (*corev1.ConfigMap, error)
}

func configMapsFor(source any, namespace string) (configMapGetter, error) {
	switch value := source.(type) {
	case configMapGetter:
		return value, nil
	case kubernetes.Interface:
		return value.CoreV1().ConfigMaps(namespace), nil
	default:
		return nil, fmt.Errorf("unsupported ConfigMap source %T", source)
	}
}

func (c *ClusterConfig) validate() error {
	if c.NATS.URL == "" {
		return fmt.Errorf("nats.url: required")
	}
	if c.NATS.Stream == "" {
		return fmt.Errorf("nats.stream: required")
	}
	return nil
}

// ValidateConfigNamespaces rejects a config whose namespace is not listed in
// repoNamespaces.
func (c *ClusterConfig) ValidateConfigNamespaces(set *config.Set) error {
	if c == nil {
		return fmt.Errorf("apply: cluster config is nil")
	}
	if set == nil {
		return nil
	}
	for _, cfg := range set.Configs {
		if cfg == nil {
			continue
		}
		allowed := false
		for _, namespace := range c.RepoNamespaces {
			if namespace == cfg.Namespace {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf(
				"apply: config namespace %q is not in repoNamespaces %v",
				cfg.Namespace,
				c.RepoNamespaces,
			)
		}
	}
	return nil
}

// WorkflowTTL parses the configured workflow TTL.
func (c *ClusterConfig) WorkflowTTL() (time.Duration, error) {
	if c.Limits.WorkflowTTL == "" {
		return config.DefaultWorkflowTTL, nil
	}
	ttl, err := time.ParseDuration(c.Limits.WorkflowTTL)
	if err != nil || ttl <= 0 {
		return 0, fmt.Errorf("limits.workflowTTL: invalid duration %q", c.Limits.WorkflowTTL)
	}
	return ttl, nil
}

func clusterConfigError(namespace string, err error) error {
	return fmt.Errorf("cluster config in namespace %q: %w", namespace, err)
}
