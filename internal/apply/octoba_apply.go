package apply

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	// OctobaConfigFieldManager is the field manager apply uses for its
	// server-side apply.
	OctobaConfigFieldManager = "octoba-apply"
	// DefaultApplyTimeout is how long apply waits for Ready=True.
	DefaultApplyTimeout = 2 * time.Minute
	// OctobaConfigCRDName is the CustomResourceDefinition apply requires.
	OctobaConfigCRDName = "octobaconfigs.octoba.io"
	defaultApplyPoll    = 500 * time.Millisecond
)

// finalReadyReasons are the controller reasons apply does not wait on.
var finalReadyReasons = map[string]struct{}{
	"Invalid":               {},
	"MissingSecret":         {},
	"StreamRejectedSubject": {},
	"NameConflict":          {},
	"NamespaceNotAllowed":   {},
}

var (
	octobaConfigResource = schema.GroupVersionResource{
		Group:    "octoba.io",
		Version:  "v1alpha1",
		Resource: "octobaconfigs",
	}
	customResourceDefinitionResource = schema.GroupVersionResource{
		Group:    "apiextensions.k8s.io",
		Version:  "v1",
		Resource: "customresourcedefinitions",
	}
)

// OctobaConfigClient checks, reads, and server-side applies OctobaConfig resources.
type OctobaConfigClient interface {
	CheckInstalled(ctx context.Context) error
	Get(ctx context.Context, namespace, name string) (*OctobaConfig, error)
	Apply(ctx context.Context, config *OctobaConfig) (*OctobaConfig, error)
}

// OctobaConfigStore reads and writes OctobaConfig resources through a dynamic
// Kubernetes client.
type OctobaConfigStore struct {
	Dynamic dynamic.Interface
}

// NewOctobaConfigStore returns a store backed by the dynamic client.
func NewOctobaConfigStore(client dynamic.Interface) *OctobaConfigStore {
	return &OctobaConfigStore{Dynamic: client}
}

// CheckInstalled verifies the OctobaConfig CustomResourceDefinition exists.
func (s *OctobaConfigStore) CheckInstalled(ctx context.Context) error {
	if s.Dynamic == nil {
		return fmt.Errorf("check OctobaConfig CRD %q: dynamic client is nil", OctobaConfigCRDName)
	}
	_, err := s.Dynamic.Resource(customResourceDefinitionResource).Get(ctx, OctobaConfigCRDName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return fmt.Errorf(
			"OctobaConfig CRD %q is not installed; install or upgrade the Helm chart",
			OctobaConfigCRDName,
		)
	}
	if err != nil {
		return fmt.Errorf("get CustomResourceDefinition %q: %w", OctobaConfigCRDName, err)
	}
	return nil
}

// Get returns one OctobaConfig from a namespace.
func (s *OctobaConfigStore) Get(ctx context.Context, namespace, name string) (*OctobaConfig, error) {
	if s.Dynamic == nil {
		return nil, fmt.Errorf("get OctobaConfig %q in namespace %q: dynamic client is nil", name, namespace)
	}
	object, err := s.Dynamic.Resource(octobaConfigResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return octobaConfigFromUnstructured(object)
}

// List returns every OctobaConfig in a namespace.
func (s *OctobaConfigStore) List(ctx context.Context, namespace string) ([]*OctobaConfig, error) {
	if s.Dynamic == nil {
		return nil, fmt.Errorf("list OctobaConfigs in namespace %q: dynamic client is nil", namespace)
	}
	list, err := s.Dynamic.Resource(octobaConfigResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list OctobaConfigs in namespace %q: %w", namespace, err)
	}

	configs := make([]*OctobaConfig, 0, len(list.Items))
	for index := range list.Items {
		cfg, err := octobaConfigFromUnstructured(&list.Items[index])
		if err != nil {
			return nil, err
		}
		configs = append(configs, cfg)
	}
	return configs, nil
}

// Apply server-side applies an OctobaConfig and returns the stored resource.
func (s *OctobaConfigStore) Apply(ctx context.Context, cfg *OctobaConfig) (*OctobaConfig, error) {
	if cfg == nil {
		return nil, fmt.Errorf("apply OctobaConfig: config is nil")
	}
	if s.Dynamic == nil {
		return nil, fmt.Errorf("apply OctobaConfig %q: dynamic client is nil", cfg.Name)
	}
	object, err := octobaConfigObject(cfg)
	if err != nil {
		return nil, err
	}
	resource := s.Dynamic.Resource(octobaConfigResource).Namespace(cfg.Namespace)
	stored, applyErr := resource.Apply(
		ctx,
		cfg.Name,
		object,
		metav1.ApplyOptions{FieldManager: OctobaConfigFieldManager, Force: true},
	)
	if applyErr != nil {
		if ctx.Err() != nil || !ssaFallbackEligible(applyErr) {
			return nil, fmt.Errorf("apply OctobaConfig %q in namespace %q: %w", cfg.Name, cfg.Namespace, applyErr)
		}
		var err error
		stored, err = s.writeWithoutApply(ctx, resource, object, applyErr)
		if err != nil {
			return nil, err
		}
	}
	result, err := octobaConfigFromUnstructured(stored)
	if err != nil {
		return nil, err
	}
	if result.Generation == 0 {
		result.Generation = 1
	}
	return result, nil
}

func ssaFallbackEligible(err error) bool {
	return apierrors.IsMethodNotSupported(err) ||
		apierrors.IsNotAcceptable(err) ||
		apierrors.IsUnsupportedMediaType(err)
}

func (s *OctobaConfigStore) writeWithoutApply(
	ctx context.Context,
	resource dynamic.ResourceInterface,
	object *unstructured.Unstructured,
	applyErr error,
) (*unstructured.Unstructured, error) {
	namespace := object.GetNamespace()
	name := object.GetName()

	current, err := resource.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		created, createErr := resource.Create(ctx, object, metav1.CreateOptions{FieldManager: OctobaConfigFieldManager})
		if createErr != nil {
			return nil, fmt.Errorf(
				"apply OctobaConfig %q in namespace %q: %w",
				name,
				namespace,
				createErr,
			)
		}
		return created, nil
	}
	if err != nil {
		return nil, fmt.Errorf(
			"apply OctobaConfig %q in namespace %q (server-side apply failed: %w): get existing resource: %w",
			name,
			namespace,
			applyErr,
			err,
		)
	}

	object, err = mergeRenderedObject(current, object, [][]string{{"spec"}})
	if err != nil {
		return nil, fmt.Errorf(
			"apply OctobaConfig %q in namespace %q: %w",
			name,
			namespace,
			err,
		)
	}
	updated, err := resource.Update(ctx, object, metav1.UpdateOptions{FieldManager: OctobaConfigFieldManager})
	if err != nil {
		return nil, fmt.Errorf(
			"apply OctobaConfig %q in namespace %q: %w",
			name,
			namespace,
			err,
		)
	}
	return updated, nil
}

// OctobaApplyInputs are the validated inputs for applying a repository config.
type OctobaApplyInputs struct {
	Set                 *config.Set
	Cluster             *ClusterConfig
	Identity            repository.Identity
	GitPrivateKey       []byte
	GitKnownHosts       []byte
	GitHubAppID         []byte
	GitHubAppPrivateKey []byte
	ModelAPIKeys        map[string][]byte
}

// OctobaApplyRuntime holds the clients and timing apply uses.
type OctobaApplyRuntime struct {
	Client       kubernetes.Interface
	Configs      OctobaConfigClient
	Timeout      time.Duration
	PollInterval time.Duration
}

// ApplyOctobaConfig checks the namespace allowlist and installed CRD, writes
// the repository Secrets, applies its OctobaConfig, and waits for the applied
// generation to report Ready=True. It does not connect to NATS or touch
// generated workflow resources.
func ApplyOctobaConfig(ctx context.Context, inputs OctobaApplyInputs, runtime OctobaApplyRuntime) error {
	if inputs.Set == nil || len(inputs.Set.Configs) == 0 {
		return nil
	}
	if runtime.Client == nil {
		return fmt.Errorf("apply: Kubernetes client is nil")
	}
	if runtime.Configs == nil {
		return fmt.Errorf("apply: OctobaConfig client is nil")
	}
	if inputs.Cluster == nil {
		return fmt.Errorf("apply: cluster config is nil")
	}
	if err := inputs.Cluster.ValidateConfigNamespaces(inputs.Set); err != nil {
		return err
	}
	if err := runtime.Configs.CheckInstalled(ctx); err != nil {
		return err
	}

	for _, cfg := range inputs.Set.Configs {
		if cfg == nil {
			return fmt.Errorf("apply: config is nil")
		}
		if err := applyRepositoryConfig(ctx, cfg, inputs, runtime); err != nil {
			return err
		}
	}
	return nil
}

func applyRepositoryConfig(
	ctx context.Context,
	cfg *config.Config,
	inputs OctobaApplyInputs,
	runtime OctobaApplyRuntime,
) error {
	if err := cfg.ValidateWebhooks(); err != nil {
		return err
	}
	if err := validateRepositorySecrets(ctx, runtime.Client, cfg); err != nil {
		return err
	}
	if err := applyGitSecret(ctx, runtime.Client, cfg, inputs); err != nil {
		return err
	}
	openCodeSecret, err := applyOpenCodeSecret(ctx, runtime.Client, cfg, inputs)
	if err != nil {
		return err
	}

	resource, err := RenderOctobaConfig(cfg, inputs.Identity, openCodeSecret)
	if err != nil {
		return err
	}
	applied, err := runtime.Configs.Apply(ctx, resource)
	if err != nil {
		return err
	}

	return waitForReady(ctx, runtime, applied)
}

func validateRepositorySecrets(ctx context.Context, client kubernetes.Interface, cfg *config.Config) error {
	secrets := client.CoreV1().Secrets(cfg.Namespace)
	if _, err := secrets.Get(ctx, NATSSecretName, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf(
				"apply: namespace %q is missing the %q Secret; install or upgrade the Helm chart to create it",
				cfg.Namespace,
				NATSSecretName,
			)
		}
		return fmt.Errorf("get Secret %q in namespace %q: %w", NATSSecretName, cfg.Namespace, err)
	}

	for _, workflow := range sortedWorkflows(cfg) {
		for _, mount := range workflow.Secrets {
			secret, err := secrets.Get(ctx, mount.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return fmt.Errorf(
					"apply: %s: workflow %q: Secret %q is missing from namespace %q",
					cfg.File,
					workflow.Name,
					mount.Name,
					cfg.Namespace,
				)
			}
			if err != nil {
				return fmt.Errorf("get Secret %q in namespace %q: %w", mount.Name, cfg.Namespace, err)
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
	return nil
}

func applyGitSecret(
	ctx context.Context,
	client kubernetes.Interface,
	cfg *config.Config,
	inputs OctobaApplyInputs,
) error {
	needs, required := requiredGitSecret(cfg)
	if !required {
		return nil
	}

	secrets := client.CoreV1().Secrets(cfg.Namespace)
	existing, err := secrets.Get(ctx, GitSecretName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("get Secret %q in namespace %q: %w", GitSecretName, cfg.Namespace, err)
	}
	if apierrors.IsNotFound(err) {
		existing = nil
	}

	credentials := GitCredentials{
		PrivateKey:          inputs.GitPrivateKey,
		KnownHosts:          inputs.GitKnownHosts,
		GitHubAppID:         inputs.GitHubAppID,
		GitHubAppPrivateKey: inputs.GitHubAppPrivateKey,
	}
	desired, changed, err := renderGitSecret(cfg.Namespace, existing, needs, credentials)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if existing == nil {
		if _, err := secrets.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Secret %q in namespace %q: %w", GitSecretName, cfg.Namespace, err)
		}
		return nil
	}
	desired.ResourceVersion = existing.ResourceVersion
	if _, err := secrets.Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Secret %q in namespace %q: %w", GitSecretName, cfg.Namespace, err)
	}
	return nil
}

func requiredGitSecret(cfg *config.Config) (gitSecretRequirements, bool) {
	if cfg == nil || len(cfg.Repos) == 0 {
		return gitSecretRequirements{}, false
	}
	var needs gitSecretRequirements
	for _, repo := range cfg.Repos {
		if repo.Transport == config.HTTPSTransport {
			needs.https = true
		} else {
			needs.ssh = true
		}
	}
	return needs, true
}

func applyOpenCodeSecret(
	ctx context.Context,
	client kubernetes.Interface,
	cfg *config.Config,
	inputs OctobaApplyInputs,
) (string, error) {
	providers := OpenCodeProviders(cfg)
	if len(providers) == 0 {
		return "", nil
	}

	name := RenderOpenCodeSecretName(inputs.Identity.Identifier, cfg.Name)
	secrets := client.CoreV1().Secrets(cfg.Namespace)
	existing, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return "", fmt.Errorf("get Secret %q in namespace %q: %w", name, cfg.Namespace, err)
	}
	if apierrors.IsNotFound(err) {
		existing = nil
	}

	keys, err := ResolveOpenCodeKeys(providers, existing, inputs.ModelAPIKeys)
	if err != nil {
		return "", fmt.Errorf("%s: %w", cfg.File, err)
	}
	desired, err := RenderOpenCodeSecret(cfg, inputs.Identity, keys)
	if err != nil {
		return "", fmt.Errorf("%s: %w", cfg.File, err)
	}
	if desired == nil {
		return "", nil
	}

	if existing == nil {
		if _, err := secrets.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return "", fmt.Errorf("create Secret %q in namespace %q: %w", name, cfg.Namespace, err)
		}
	} else {
		desired.ResourceVersion = existing.ResourceVersion
		if _, err := secrets.Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
			return "", fmt.Errorf("update Secret %q in namespace %q: %w", name, cfg.Namespace, err)
		}
	}
	return name, nil
}

func waitForReady(ctx context.Context, runtime OctobaApplyRuntime, applied *OctobaConfig) error {
	if applied == nil {
		return fmt.Errorf("apply: OctobaConfig apply returned no resource")
	}

	timeout := runtime.Timeout
	if timeout <= 0 {
		timeout = DefaultApplyTimeout
	}
	interval := runtime.PollInterval
	if interval <= 0 {
		interval = defaultApplyPoll
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	namespace := applied.Namespace
	name := applied.Name
	generation := applied.Generation
	var last *OctobaConfig
	for {
		current, err := runtime.Configs.Get(waitCtx, namespace, name)
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("wait for OctobaConfig %q in namespace %q: %w", name, namespace, ctx.Err())
			}
			if waitCtx.Err() != nil {
				return readyTimeoutError(name, namespace, last)
			}
			return fmt.Errorf("get OctobaConfig %q in namespace %q: %w", name, namespace, err)
		}
		last = current
		if configReady(current, generation) {
			return nil
		}
		if condition, ok := configFinal(current, generation); ok {
			return readyFinalError(name, namespace, condition)
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for OctobaConfig %q in namespace %q: %w", name, namespace, ctx.Err())
		case <-waitCtx.Done():
			return readyTimeoutError(name, namespace, last)
		case <-ticker.C:
		}
	}
}

func configReady(cfg *OctobaConfig, generation int64) bool {
	if cfg == nil || cfg.Status.ObservedGeneration < generation {
		return false
	}
	for _, condition := range cfg.Status.Conditions {
		if condition.Type == "Ready" {
			return condition.Status == "True"
		}
	}
	return false
}

func configFinal(cfg *OctobaConfig, generation int64) (OctobaCondition, bool) {
	if cfg == nil {
		return OctobaCondition{}, false
	}
	condition, ok := readyCondition(cfg)
	if !ok || condition.Status != "False" {
		return OctobaCondition{}, false
	}
	if cfg.Status.ObservedGeneration < generation {
		return OctobaCondition{}, false
	}
	if observed := condition.ObservedGeneration; observed != 0 && observed < generation {
		return OctobaCondition{}, false
	}
	if _, ok := finalReadyReasons[condition.Reason]; !ok {
		return OctobaCondition{}, false
	}
	return condition, true
}

func readyFinalError(name, namespace string, condition OctobaCondition) error {
	return fmt.Errorf(
		"wait for OctobaConfig %q in namespace %q: Ready=False reason %q: %s",
		name,
		namespace,
		condition.Reason,
		condition.Message,
	)
}

func readyTimeoutError(name, namespace string, cfg *OctobaConfig) error {
	condition, ok := readyCondition(cfg)
	if !ok {
		return fmt.Errorf(
			"wait for OctobaConfig %q in namespace %q: timed out before the controller wrote a Ready condition",
			name,
			namespace,
		)
	}
	if condition.Reason != "" {
		return fmt.Errorf(
			"wait for OctobaConfig %q in namespace %q: timed out with Ready=%s reason %q: %s",
			name,
			namespace,
			condition.Status,
			condition.Reason,
			condition.Message,
		)
	}
	return fmt.Errorf(
		"wait for OctobaConfig %q in namespace %q: timed out with Ready=%s: %s",
		name,
		namespace,
		condition.Status,
		condition.Message,
	)
}

func readyCondition(cfg *OctobaConfig) (OctobaCondition, bool) {
	if cfg == nil {
		return OctobaCondition{}, false
	}
	for _, condition := range cfg.Status.Conditions {
		if condition.Type == "Ready" {
			return condition, true
		}
	}
	return OctobaCondition{}, false
}

func octobaConfigObject(cfg *OctobaConfig) (*unstructured.Unstructured, error) {
	if cfg == nil {
		return nil, fmt.Errorf("encode OctobaConfig: config is nil")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode OctobaConfig %q: %w", cfg.Name, err)
	}
	var object map[string]interface{}
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("encode OctobaConfig %q: %w", cfg.Name, err)
	}
	unstructuredObject := &unstructured.Unstructured{Object: object}
	unstructuredObject.SetAPIVersion(OctobaConfigAPIVersion)
	unstructuredObject.SetKind(OctobaConfigKind)
	unstructuredObject.SetNamespace(cfg.Namespace)
	unstructuredObject.SetName(cfg.Name)
	return unstructuredObject, nil
}

func octobaConfigFromUnstructured(object *unstructured.Unstructured) (*OctobaConfig, error) {
	if object == nil {
		return nil, fmt.Errorf("decode OctobaConfig: object is nil")
	}
	data, err := json.Marshal(object.Object)
	if err != nil {
		return nil, fmt.Errorf("decode OctobaConfig %q: %w", object.GetName(), err)
	}
	cfg := &OctobaConfig{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("decode OctobaConfig %q: %w", object.GetName(), err)
	}
	if cfg.APIVersion == "" {
		cfg.APIVersion = OctobaConfigAPIVersion
	}
	if cfg.Kind == "" {
		cfg.Kind = OctobaConfigKind
	}
	return cfg, nil
}
