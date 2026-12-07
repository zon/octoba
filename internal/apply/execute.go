package apply

import (
	"context"
	"fmt"
	"sort"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

// PlanExecutor performs the client calls for an apply plan.
type PlanExecutor struct {
	Resources       ResourceStore
	Stream          StreamClient
	Leases          typedcoordv1.LeaseInterface
	StreamNamespace string
	StreamName      string
	LeaseOptions    StreamLeaseOptions
}

// Execute runs every operation in plan order.
func (e *PlanExecutor) Execute(ctx context.Context, plan *Plan) error {
	if plan == nil {
		return nil
	}
	for _, operation := range plan.Operations {
		if err := e.execute(ctx, operation); err != nil {
			return err
		}
	}
	return nil
}

func (e *PlanExecutor) execute(ctx context.Context, operation Operation) error {
	switch operation.Action {
	case ActionAddStreamSubjects:
		_, err := AddStreamSubjects(
			ctx,
			e.Stream,
			e.Leases,
			e.StreamNamespace,
			e.StreamName,
			operation.Subjects,
			e.LeaseOptions,
		)
		return err
	case ActionCreate:
		if e.Resources == nil {
			return fmt.Errorf("create %s %q: resource store is nil", operation.Resource.Kind, operation.Resource.Name)
		}
		return e.Resources.Create(ctx, operation.Resource)
	case ActionUpdate:
		if e.Resources == nil {
			return fmt.Errorf("update %s %q: resource store is nil", operation.Resource.Kind, operation.Resource.Name)
		}
		return e.Resources.Update(ctx, operation.Resource)
	case ActionDelete:
		if e.Resources == nil {
			return fmt.Errorf("delete %s %q: resource store is nil", operation.Resource.Kind, operation.Resource.Name)
		}
		return e.Resources.Delete(ctx, operation.Resource)
	default:
		return fmt.Errorf("apply: unknown action %q", operation.Action)
	}
}

// ApplyInputs are the validated inputs for applying a config set.
type ApplyInputs struct {
	Set           *config.Set
	Identity      repository.Identity
	Cluster       *ClusterConfig
	Secret        *corev1.Secret
	GitPrivateKey []byte
	GitKnownHosts []byte
}

// GitCredentials are the SSH files apply writes to a missing git Secret.
type GitCredentials struct {
	PrivateKey []byte
	KnownHosts []byte
}

// ApplyRuntime holds the clients apply uses.
type ApplyRuntime struct {
	Resources    ResourceStore
	Stream       StreamClient
	Leases       typedcoordv1.LeaseInterface
	LeaseOptions StreamLeaseOptions
}

// ApplyConfigSet renders the complete resource set, builds the apply plan, and
// executes it. It reads the stream and every existing resource before the plan
// changes anything.
func ApplyConfigSet(ctx context.Context, inputs ApplyInputs, runtime ApplyRuntime) error {
	if inputs.Set == nil || len(inputs.Set.Configs) == 0 {
		return nil
	}
	if inputs.Cluster == nil {
		return fmt.Errorf("apply: cluster config is nil")
	}
	if runtime.Resources == nil {
		return fmt.Errorf("apply: resource store is nil")
	}

	rendered, err := renderConfigSet(inputs)
	if err != nil {
		return err
	}

	namespaces := resourceNamespaces(inputs.Set)
	existing, err := runtime.Resources.ListExisting(ctx, namespaces)
	if err != nil {
		return err
	}
	if err := requireNATSSecrets(inputs.Set, existing); err != nil {
		return err
	}
	if err := requireMountedSecrets(inputs.Set, existing); err != nil {
		return err
	}
	credentials := GitCredentials{PrivateKey: inputs.GitPrivateKey, KnownHosts: inputs.GitKnownHosts}
	if err := ensureGitSecrets(ctx, inputs.Set, existing, credentials, runtime.Resources); err != nil {
		return err
	}

	stream, err := ReadStream(
		ctx,
		runtime.Stream,
		runtime.Leases,
		inputs.Set.OctobaNamespace,
		inputs.Cluster.NATS.Stream,
		runtime.LeaseOptions,
	)
	if err != nil {
		return err
	}

	if err := setDispatcherStates(rendered, existing, inputs, stream); err != nil {
		return err
	}

	plan, err := BuildPlan(inputs.Identity, rendered, existing)
	if err != nil {
		return err
	}

	executor := &PlanExecutor{
		Resources:       runtime.Resources,
		Stream:          runtime.Stream,
		Leases:          runtime.Leases,
		StreamNamespace: inputs.Set.OctobaNamespace,
		StreamName:      inputs.Cluster.NATS.Stream,
		LeaseOptions:    runtime.LeaseOptions,
	}
	return executor.Execute(ctx, plan)
}

func renderConfigSet(inputs ApplyInputs) ([]*ConfigResources, error) {
	rendered := make([]*ConfigResources, 0, len(inputs.Set.Configs))
	for _, cfg := range inputs.Set.Configs {
		if cfg == nil {
			return nil, fmt.Errorf("apply: config is nil")
		}
		workflows, err := RenderWorkflowResources(
			cfg,
			inputs.Identity,
			inputs.Cluster,
			inputs.Secret,
		)
		if err != nil {
			return nil, err
		}
		rendered = append(rendered, &ConfigResources{Config: cfg, Workflows: workflows})
	}
	return rendered, nil
}

func setDispatcherStates(
	rendered []*ConfigResources,
	existing ExistingResources,
	inputs ApplyInputs,
	stream *nats.StreamInfo,
) error {
	for _, item := range rendered {
		previous, found, err := previousDispatcherState(existing, inputs.Identity, item.Config)
		if err != nil {
			return err
		}
		if !found {
			previous = DispatcherState{}
		}

		state, err := UpdateDispatcherState(previous, stream, item.Config)
		if err != nil {
			return err
		}
		dispatcher, err := RenderDispatcherConfigMap(item.Config, inputs.Identity, state)
		if err != nil {
			return err
		}
		item.Dispatcher = dispatcher
	}
	return nil
}

func previousDispatcherState(
	existing ExistingResources,
	identity repository.Identity,
	cfg *config.Config,
) (DispatcherState, bool, error) {
	name := RenderDispatcherConfigMapName(identity.Identifier, cfg.Name)
	for _, configMap := range existing.ConfigMaps {
		if configMap == nil || configMap.Namespace != cfg.OctobaNamespace || configMap.Name != name {
			continue
		}
		if configMap.Labels[ManagedByLabel] != managedByValue ||
			configMap.Labels[PartOfLabel] != identity.Identifier ||
			configMap.Labels[InstanceLabel] != cfg.Name {
			return DispatcherState{}, false, nil
		}
		state, err := ReadDispatcherState(configMap)
		return state, true, err
	}
	return DispatcherState{}, false, nil
}

func requireNATSSecrets(set *config.Set, existing ExistingResources) error {
	required := make(map[string]struct{})
	for _, cfg := range set.Configs {
		if cfg == nil || cfg.Namespace == "" {
			continue
		}
		required[cfg.Namespace] = struct{}{}
	}

	present := make(map[string]struct{})
	for _, secret := range existing.Secrets {
		if secret != nil && secret.Name == NATSSecretName {
			present[secret.Namespace] = struct{}{}
		}
	}

	namespaces := make([]string, 0, len(required))
	for namespace := range required {
		namespaces = append(namespaces, namespace)
	}
	sort.Strings(namespaces)
	for _, namespace := range namespaces {
		if _, ok := present[namespace]; ok {
			continue
		}
		return fmt.Errorf(
			"apply: namespace %q is missing the %q Secret; install or upgrade the Helm chart to create it",
			namespace,
			NATSSecretName,
		)
	}
	return nil
}

func requireMountedSecrets(set *config.Set, existing ExistingResources) error {
	secrets := make(map[string]map[string]*corev1.Secret)
	for _, secret := range existing.Secrets {
		if secret == nil {
			continue
		}
		if secrets[secret.Namespace] == nil {
			secrets[secret.Namespace] = make(map[string]*corev1.Secret)
		}
		secrets[secret.Namespace][secret.Name] = secret
	}

	for _, cfg := range set.Configs {
		if cfg == nil {
			continue
		}
		for _, workflow := range sortedWorkflows(cfg) {
			for _, mount := range workflow.Secrets {
				secret := secrets[cfg.Namespace][mount.Name]
				if secret == nil {
					return fmt.Errorf(
						"apply: %s: workflow %q: Secret %q is missing from namespace %q",
						cfg.File,
						workflow.Name,
						mount.Name,
						cfg.Namespace,
					)
				}
				key := mount.FileKey()
				if key == "" {
					continue
				}
				if _, ok := secret.Data[key]; !ok {
					return fmt.Errorf(
						"apply: %s: workflow %q: Secret %q in namespace %q is missing key %q",
						cfg.File,
						workflow.Name,
						mount.Name,
						cfg.Namespace,
						key,
					)
				}
			}
		}
	}
	return nil
}

func ensureGitSecrets(
	ctx context.Context,
	set *config.Set,
	existing ExistingResources,
	credentials GitCredentials,
	store ResourceStore,
) error {
	required := make(map[string]struct{})
	for _, cfg := range set.Configs {
		if cfg == nil || len(cfg.Repos) == 0 {
			continue
		}
		required[cfg.Namespace] = struct{}{}
	}

	present := make(map[string]*corev1.Secret)
	for _, secret := range existing.Secrets {
		if secret != nil && secret.Name == GitSecretName {
			present[secret.Namespace] = secret
		}
	}

	namespaces := make([]string, 0, len(required))
	for namespace := range required {
		namespaces = append(namespaces, namespace)
	}
	sort.Strings(namespaces)
	for _, namespace := range namespaces {
		secret, ok := present[namespace]
		if ok && len(secret.Data[GitPrivateKey]) > 0 {
			continue
		}
		if len(credentials.PrivateKey) == 0 {
			if !ok {
				return fmt.Errorf(
					"apply: namespace %q is missing the %q Secret with an %q key; create it or pass --git-private-key",
					namespace,
					GitSecretName,
					GitPrivateKey,
				)
			}
			return fmt.Errorf(
				"apply: %q Secret in namespace %q is missing the %q key; add it or pass --git-private-key",
				GitSecretName,
				namespace,
				GitPrivateKey,
			)
		}

		desired := renderGitSecret(namespace, secret, credentials)
		if ok {
			if err := store.Update(ctx, secretResource(desired)); err != nil {
				return err
			}
			continue
		}
		if err := store.Create(ctx, secretResource(desired)); err != nil {
			return err
		}
	}
	return nil
}

func renderGitSecret(namespace string, existing *corev1.Secret, credentials GitCredentials) *corev1.Secret {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: GitSecretName, Namespace: namespace}}
	if existing != nil {
		secret = existing.DeepCopy()
	}
	if secret.Data == nil {
		secret.Data = make(map[string][]byte)
	}
	secret.Data[GitPrivateKey] = append([]byte(nil), credentials.PrivateKey...)
	if credentials.KnownHosts != nil {
		secret.Data[GitKnownHosts] = append([]byte(nil), credentials.KnownHosts...)
	}
	secret.Type = corev1.SecretTypeSSHAuth
	return secret
}

func resourceNamespaces(set *config.Set) []string {
	seen := make(map[string]struct{}, len(set.Configs)+1)
	for _, cfg := range set.Configs {
		if cfg == nil || cfg.Namespace == "" {
			continue
		}
		seen[cfg.Namespace] = struct{}{}
	}
	if set.OctobaNamespace != "" {
		seen[set.OctobaNamespace] = struct{}{}
	}

	namespaces := make([]string, 0, len(seen))
	for namespace := range seen {
		namespaces = append(namespaces, namespace)
	}
	sort.Strings(namespaces)
	return namespaces
}
