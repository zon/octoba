package apply

import (
	"context"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	// ConsumerPrefix starts the name of every durable consumer.
	ConsumerPrefix = "octoba-"

	stateConfigMapSuffix = "-state"

	// DefaultDeleteTimeout is how long delete waits for the OctobaConfig
	// finalizer to finish.
	DefaultDeleteTimeout = 2 * time.Minute
	defaultDeletePoll    = 500 * time.Millisecond
)

// OctobaConfigDeleteClient reads and deletes OctobaConfig resources.
type OctobaConfigDeleteClient interface {
	Get(ctx context.Context, namespace, name string) (*OctobaConfig, error)
	Delete(ctx context.Context, namespace, name string) error
}

// DeleteInputs are the inputs for deleting a repository's OctobaConfig.
type DeleteInputs struct {
	Set       *config.Set
	Identity  repository.Identity
	Config    string
	Namespace string
	Name      string
}

// OctobaDeleteInputs is an alias for DeleteInputs.
type OctobaDeleteInputs = DeleteInputs

// DeleteRuntime holds the clients and timing delete uses.
type DeleteRuntime struct {
	Client       kubernetes.Interface
	Configs      any
	Dynamic      dynamic.Interface
	Timeout      time.Duration
	PollInterval time.Duration
}

// OctobaDeleteRuntime is an alias for DeleteRuntime.
type OctobaDeleteRuntime = DeleteRuntime

// DeleteOctobaConfig deletes each repository OctobaConfig and its OpenCode
// Secret, then waits for the finalizer to remove the config. It leaves stream
// subjects, shared Secrets, chart resources, and created Workflows alone.
func DeleteOctobaConfig(ctx context.Context, inputs DeleteInputs, runtime DeleteRuntime) error {
	if inputs.Identity.Identifier == "" && inputs.Name == "" {
		return fmt.Errorf("delete: repository identity is empty")
	}
	if inputs.Set == nil || len(inputs.Set.Configs) == 0 {
		if inputs.Namespace == "" {
			return fmt.Errorf("delete: config set is empty")
		}
		name := inputs.Name
		if name == "" {
			name = inputs.Identity.Identifier
		}
		configs, err := deleteConfigClient(runtime)
		if err != nil {
			return err
		}
		target := deleteTarget{namespace: inputs.Namespace, name: name}
		if err := deleteOctobaConfig(ctx, configs, target); err != nil {
			return err
		}
		return waitForDeletedConfigs(ctx, runtime, configs, []deleteTarget{target})
	}

	configs, err := deleteConfigClient(runtime)
	if err != nil {
		return err
	}

	var pending []deleteTarget
	for _, cfg := range inputs.Set.Configs {
		if cfg == nil {
			return fmt.Errorf("delete: config is nil")
		}
		if inputs.Config != "" && cfg.Name != inputs.Config {
			continue
		}
		name := inputs.Identity.Identifier
		if name == "" {
			name = inputs.Name
		}
		target := deleteTarget{
			namespace: cfg.Namespace,
			name:      name,
		}
		if err := deleteOctobaConfig(ctx, configs, target); err != nil {
			return err
		}
		if err := deleteOpenCodeSecret(ctx, runtime.Client, inputs.Identity, cfg); err != nil {
			return err
		}
		pending = append(pending, target)
	}

	return waitForDeletedConfigs(ctx, runtime, configs, pending)
}

type deleteTarget struct {
	namespace string
	name      string
}

func deleteConfigClient(runtime DeleteRuntime) (OctobaConfigDeleteClient, error) {
	if runtime.Configs != nil {
		if client, ok := runtime.Configs.(OctobaConfigDeleteClient); ok {
			return client, nil
		}
		if client, ok := runtime.Configs.(octobaConfigDeleteByObject); ok {
			return &deleteConfigObjectAdapter{client: client}, nil
		}
	}
	if runtime.Dynamic != nil {
		return NewOctobaConfigStore(runtime.Dynamic), nil
	}
	return nil, fmt.Errorf("delete: OctobaConfig client is nil")
}

type octobaConfigDeleteByObject interface {
	Get(ctx context.Context, namespace, name string) (*OctobaConfig, error)
	Delete(ctx context.Context, cfg *OctobaConfig) error
}

type deleteConfigObjectAdapter struct {
	client octobaConfigDeleteByObject
}

func (a *deleteConfigObjectAdapter) Get(
	ctx context.Context,
	namespace, name string,
) (*OctobaConfig, error) {
	return a.client.Get(ctx, namespace, name)
}

func (a *deleteConfigObjectAdapter) Delete(ctx context.Context, namespace, name string) error {
	return a.client.Delete(ctx, &OctobaConfig{ObjectMeta: metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
	}})
}

func deleteOctobaConfig(
	ctx context.Context,
	client OctobaConfigDeleteClient,
	target deleteTarget,
) error {
	err := client.Delete(ctx, target.namespace, target.name)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(
			"delete OctobaConfig %q in namespace %q: %w",
			target.name,
			target.namespace,
			err,
		)
	}
	return nil
}

func deleteOpenCodeSecret(
	ctx context.Context,
	client kubernetes.Interface,
	identity repository.Identity,
	cfg *config.Config,
) error {
	if client == nil {
		return nil
	}
	name := RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
	err := client.CoreV1().Secrets(cfg.Namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete OpenCode Secret %q in namespace %q: %w", name, cfg.Namespace, err)
	}
	return nil
}

func waitForDeletedConfigs(
	ctx context.Context,
	runtime DeleteRuntime,
	client OctobaConfigDeleteClient,
	targets []deleteTarget,
) error {
	timeout := runtime.Timeout
	if timeout <= 0 {
		timeout = DefaultDeleteTimeout
	}
	interval := runtime.PollInterval
	if interval <= 0 {
		interval = defaultDeletePoll
	}
	if len(targets) == 0 {
		return nil
	}

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		pending := pendingConfigs(ctx, client, targets)
		if len(pending) == 0 {
			return nil
		}
		if err := pendingError(pending); err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for OctobaConfig finalizer: %w", ctx.Err())
		case <-deadline.C:
			return fmt.Errorf(
				"wait for OctobaConfig %q in namespace %q: timed out waiting for the finalizer after %s",
				pending[0].name,
				pending[0].namespace,
				timeout,
			)
		case <-ticker.C:
		}
	}
}

type pendingConfig struct {
	namespace string
	name      string
	err       error
}

func pendingConfigs(
	ctx context.Context,
	client OctobaConfigDeleteClient,
	targets []deleteTarget,
) []pendingConfig {
	pending := make([]pendingConfig, 0, len(targets))
	for _, target := range targets {
		_, err := client.Get(ctx, target.namespace, target.name)
		if apierrors.IsNotFound(err) {
			continue
		}
		pending = append(pending, pendingConfig{
			namespace: target.namespace,
			name:      target.name,
			err:       err,
		})
	}
	return pending
}

func pendingError(pending []pendingConfig) error {
	for _, item := range pending {
		if item.err == nil {
			continue
		}
		return fmt.Errorf(
			"get OctobaConfig %q in namespace %q while waiting for the finalizer: %w",
			item.name,
			item.namespace,
			item.err,
		)
	}
	return nil
}

// DeleteConfigSet deletes a repository's OctobaConfig and waits for its
// finalizer. It is the older name for DeleteOctobaConfig.
func DeleteConfigSet(ctx context.Context, inputs DeleteInputs, runtime DeleteRuntime) error {
	return DeleteOctobaConfig(ctx, inputs, runtime)
}

// Delete removes an OctobaConfig resource.
func (s *OctobaConfigStore) Delete(ctx context.Context, namespace, name string) error {
	if s.Dynamic == nil {
		return fmt.Errorf("delete OctobaConfig %q in namespace %q: dynamic client is nil", name, namespace)
	}
	return s.Dynamic.Resource(octobaConfigResource).Namespace(namespace).Delete(
		ctx,
		name,
		backgroundDeleteOptions(),
	)
}
