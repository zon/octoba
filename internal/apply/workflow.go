package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	// ManagedByLabel marks every resource Octoba manages.
	ManagedByLabel = "app.kubernetes.io/managed-by"
	// PartOfLabel holds the repository identifier.
	PartOfLabel = "app.kubernetes.io/part-of"
	// InstanceLabel holds the config file name.
	InstanceLabel = "app.kubernetes.io/instance"
	// ComponentLabel identifies the part a resource belongs to.
	ComponentLabel = "app.kubernetes.io/component"
	// RepositoryAnnotation holds the full repository host and path.
	RepositoryAnnotation = "octoba.io/repo"

	// WorkComponent marks a workflow's work ConfigMap.
	WorkComponent = "work"
	// WorkConfigMapKey holds the work settings in a work ConfigMap.
	WorkConfigMapKey = "work.yaml"

	openCodeVolumeName = "opencode"
	openCodeMountPath  = "/etc/opencode/opencode.json"

	// WorkflowTemplateAPIVersion is the Argo Workflows API version.
	WorkflowTemplateAPIVersion = "argoproj.io/v1alpha1"
	// WorkflowTemplateKind is the Argo Workflows template kind.
	WorkflowTemplateKind = "WorkflowTemplate"
	// NATSSecretName is the chart-created NATS Secret in each repo namespace.
	NATSSecretName = "octoba-nats"
	// GitSecretName is the credential Secret in each repo namespace.
	GitSecretName = "octoba-git"
	// GitPrivateKey is the Secret key that holds the SSH private key.
	GitPrivateKey = "ssh-privatekey"
	// GitKnownHosts is the Secret key that holds the SSH known hosts.
	GitKnownHosts = "ssh-knownhosts"
	// GitHubAppID is the Secret key that holds the GitHub App ID.
	GitHubAppID = "github-app-id"
	// GitHubAppPrivateKey is the Secret key that holds the GitHub App private key.
	GitHubAppPrivateKey = "github-app-private-key"

	managedByValue = "Octoba"
	maxNameLength  = 63
	nameHashLength = 8

	roleBindingPurpose = "dispatcher"
	secretPurpose      = "nats"
	executorPurpose    = "executor"

	defaultServiceAccountName = "default"
)

// WorkflowTemplate is the subset of an Argo WorkflowTemplate Octoba renders.
type WorkflowTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              WorkflowTemplateSpec `json:"spec,omitempty"`
}

// WorkflowTemplateSpec holds the rendered workflow settings.
type WorkflowTemplateSpec struct {
	Arguments       *Arguments       `json:"arguments,omitempty"`
	Entrypoint      string           `json:"entrypoint,omitempty"`
	Synchronization *Synchronization `json:"synchronization,omitempty"`
	TTLStrategy     *TTLStrategy     `json:"ttlStrategy,omitempty"`
	Templates       []Template       `json:"templates,omitempty"`
}

// Synchronization holds the Argo locks a workflow takes before it runs.
type Synchronization struct {
	Mutexes []Mutex `json:"mutexes,omitempty"`
}

// Mutex holds one Argo mutex lock.
type Mutex struct {
	Name string `json:"name,omitempty"`
}

// Arguments holds workflow argument parameters.
type Arguments struct {
	Parameters []Parameter `json:"parameters,omitempty"`
}

// Parameter is one workflow input parameter.
type Parameter struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// TTLStrategy sets how long Argo keeps a finished Workflow.
type TTLStrategy struct {
	SecondsAfterCompletion *int32 `json:"secondsAfterCompletion,omitempty"`
}

// Template is one Argo workflow template.
type Template struct {
	Name          string            `json:"name,omitempty"`
	Inputs        Inputs            `json:"inputs,omitempty"`
	RetryStrategy *RetryStrategy    `json:"retryStrategy,omitempty"`
	Container     *corev1.Container `json:"container,omitempty"`
	Volumes       []corev1.Volume   `json:"volumes,omitempty"`
}

// Inputs holds the parameters a template accepts.
type Inputs struct {
	Parameters []Parameter `json:"parameters,omitempty"`
}

// RetryStrategy sets the workflow retry limit and policy.
type RetryStrategy struct {
	Limit       *intstr.IntOrString `json:"limit,omitempty"`
	RetryPolicy string              `json:"retryPolicy,omitempty"`
	Expression  string              `json:"expression,omitempty"`
}

// WorkConfig is the data a work step reads from its ConfigMap.
type WorkConfig struct {
	Command    []string                  `yaml:"command"`
	Args       []string                  `yaml:"args,omitempty"`
	Repos      []config.Repo             `yaml:"repos,omitempty"`
	Git        *config.Git               `yaml:"git,omitempty"`
	Input      *config.Input             `yaml:"input,omitempty"`
	Schemas    map[string]map[string]any `yaml:"schemas,omitempty"`
	Out        []config.Output           `yaml:"out,omitempty"`
	DeadLetter *config.DeadLetter        `yaml:"deadLetter,omitempty"`
	Model      string                    `yaml:"model,omitempty"`
	Attempts   int                       `yaml:"attempts"`
	Cron       string                    `yaml:"cron,omitempty"`
}

// WorkflowResources are the resources apply renders for one config file.
type WorkflowResources struct {
	WorkflowTemplates []*WorkflowTemplate
	WorkConfigMaps    []*corev1.ConfigMap
	RoleBindings      []*rbacv1.RoleBinding
	Secrets           []*corev1.Secret
}

// RenderWorkflowResources renders every workflow resource for one config file.
// The Helm chart owns the per-repo RoleBindings and NATS Secret copies.
func RenderWorkflowResources(
	cfg *config.Config,
	identity repository.Identity,
	cluster *ClusterConfig,
	_ ...*corev1.Secret,
) (*WorkflowResources, error) {
	if cfg == nil {
		return nil, fmt.Errorf("render workflow resources: config is nil")
	}
	if cluster == nil {
		return nil, fmt.Errorf("render workflow resources: cluster config is nil")
	}
	if err := cfg.ResolveNames(identity.Identifier); err != nil {
		return nil, err
	}

	resources := &WorkflowResources{}
	openCode := hasEffectiveModel(cfg)

	for _, workflow := range sortedWorkflows(cfg) {
		template, err := RenderWorkflowTemplate(cfg.Namespace, workflow, identity, cfg.Name, cluster, openCode)
		if err != nil {
			return nil, fmt.Errorf("%s: workflow %q: %w", cfg.File, workflow.Name, err)
		}
		configMap, err := RenderWorkConfigMap(cfg.Namespace, workflow, identity, cfg.Name, workflowSchemas(cfg, workflow))
		if err != nil {
			return nil, fmt.Errorf("%s: workflow %q: %w", cfg.File, workflow.Name, err)
		}
		resources.WorkflowTemplates = append(resources.WorkflowTemplates, template)
		resources.WorkConfigMaps = append(resources.WorkConfigMaps, configMap)
	}

	return resources, nil
}

// RenderWorkflowTemplate renders the WorkflowTemplate for one workflow.
func RenderWorkflowTemplate(
	namespace string,
	workflow *config.Workflow,
	identity repository.Identity,
	configName string,
	cluster *ClusterConfig,
	openCode ...bool,
) (*WorkflowTemplate, error) {
	if workflow == nil {
		return nil, fmt.Errorf("workflow is nil")
	}
	if cluster == nil {
		return nil, fmt.Errorf("cluster config is nil")
	}

	ttl, err := workflowTTL(workflow, cluster)
	if err != nil {
		return nil, err
	}
	if ttl < time.Second {
		return nil, fmt.Errorf("workflow %q: ttl %s must be at least 1s", workflow.Name, ttl)
	}
	if ttl/time.Second > math.MaxInt32 {
		return nil, fmt.Errorf("workflow %q: ttl %s exceeds maximum supported duration", workflow.Name, ttl)
	}
	ttlSeconds := int32(ttl / time.Second)
	workName := workflow.Name + "-work"
	secretName := NATSSecretName
	hasRepos := len(workflow.Repos) > 0
	secrets := workflowSecretMounts(workflow.Secrets)
	openCodeSecret := ""
	if len(openCode) > 0 && openCode[0] {
		openCodeSecret = RenderOpenCodeSecretName(identity.Identifier, configName)
	}

	template := &WorkflowTemplate{
		TypeMeta: metav1.TypeMeta{
			APIVersion: WorkflowTemplateAPIVersion,
			Kind:       WorkflowTemplateKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        workflow.Name,
			Namespace:   namespace,
			Labels:      ResourceLabels(identity, configName),
			Annotations: ResourceAnnotations(identity),
		},
		Spec: WorkflowTemplateSpec{
			Arguments:       &Arguments{Parameters: workParameters()},
			Entrypoint:      "main",
			Synchronization: workflowSynchronization(workflow),
			TTLStrategy: &TTLStrategy{
				SecondsAfterCompletion: &ttlSeconds,
			},
			Templates: []Template{{
				Name:   "main",
				Inputs: Inputs{Parameters: workParameters()},
				RetryStrategy: &RetryStrategy{
					Limit:       retryLimit(workflow.DeadLetter),
					RetryPolicy: "OnFailure",
					Expression:  "asInt(lastRetry.exitCode) != 3",
				},
				Container: workContainer(workflow, cluster, secretName, hasRepos, secrets, openCodeSecret),
				Volumes:   workVolumes(workName, secretName, hasRepos, secrets, openCodeSecret),
			}},
		},
	}
	return template, nil
}

// RenderWorkConfigMap renders the work ConfigMap for one workflow.
func RenderWorkConfigMap(namespace string, workflow *config.Workflow, identity repository.Identity, configName string, schemas map[string]map[string]any) (*corev1.ConfigMap, error) {
	labels := ResourceLabels(identity, configName)
	labels[ComponentLabel] = WorkComponent

	attempts := 1
	if workflow.DeadLetter != nil {
		attempts = workflow.DeadLetter.Attempts
	}
	command, args := workCommand(workflow)
	data, err := yaml.Marshal(WorkConfig{
		Command:    command,
		Args:       args,
		Repos:      workflow.Repos,
		Input:      workflow.Input,
		Schemas:    schemas,
		Out:        workflow.Out,
		DeadLetter: workflow.DeadLetter,
		Model:      workflow.EffectiveModel,
		Attempts:   attempts,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal work config: %w", err)
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        workflow.Name + "-work",
			Namespace:   namespace,
			Labels:      labels,
			Annotations: ResourceAnnotations(identity),
		},
		Data: map[string]string{WorkConfigMapKey: string(data)},
	}, nil
}

func workflowSchemas(cfg *config.Config, workflow *config.Workflow) map[string]map[string]any {
	names := make(map[string]struct{})
	if workflow.Input != nil && workflow.Input.Schema != "" {
		names[workflow.Input.Schema] = struct{}{}
	}
	for _, output := range workflow.Out {
		if output.Schema != "" {
			names[output.Schema] = struct{}{}
		}
	}
	if len(names) == 0 {
		return nil
	}

	schemas := make(map[string]map[string]any, len(names))
	for name := range names {
		if entry := cfg.Schemas[name]; entry != nil && entry.Document != nil {
			schemas[name] = entry.Document
		}
	}
	return schemas
}

func workCommand(workflow *config.Workflow) ([]string, []string) {
	if workflow.Prompt == "" {
		return workflow.Command, workflow.Args
	}

	command := []string{"opencode", "run"}
	if workflow.EffectiveModel == "" {
		return command, []string{workflow.Prompt}
	}
	return command, []string{"--model", workflow.EffectiveModel, workflow.Prompt}
}

// RenderRoleBinding renders the dispatcher RoleBinding for a workflow namespace.
func RenderRoleBinding(namespace, octobaNamespace string, identity repository.Identity, configName string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RenderRoleBindingName(identity.Identifier, configName),
			Namespace:   namespace,
			Labels:      ResourceLabels(identity, configName),
			Annotations: ResourceAnnotations(identity),
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "ClusterRole",
			Name:     bootstrap.ClusterRoleName,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      bootstrap.ServiceAccountName,
			Namespace: octobaNamespace,
		}},
	}
}

// RenderWorkflowExecutorRoleBinding renders the RoleBinding that lets the
// workflow pod ServiceAccount record Argo task results.
func RenderWorkflowExecutorRoleBinding(namespace string, identity repository.Identity, configName string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RenderWorkflowExecutorRoleBindingName(identity.Identifier, configName),
			Namespace:   namespace,
			Labels:      ResourceLabels(identity, configName),
			Annotations: ResourceAnnotations(identity),
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "ClusterRole",
			Name:     bootstrap.WorkflowClusterRoleName,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      defaultServiceAccountName,
			Namespace: namespace,
		}},
	}
}

// RenderSecretCopy renders a copy of the cluster NATS Secret for a workflow namespace.
func RenderSecretCopy(namespace string, identity repository.Identity, configName string, source *corev1.Secret) *corev1.Secret {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RenderSecretCopyName(identity.Identifier, configName),
			Namespace:   namespace,
			Labels:      ResourceLabels(identity, configName),
			Annotations: ResourceAnnotations(identity),
		},
		Type: source.Type,
	}
	if source.Data != nil {
		secret.Data = make(map[string][]byte, len(source.Data))
		for key, value := range source.Data {
			secret.Data[key] = append([]byte(nil), value...)
		}
	}
	return secret
}

// ResourceLabels returns the labels every apply resource carries.
func ResourceLabels(identity repository.Identity, configName string) map[string]string {
	return map[string]string{
		ManagedByLabel: managedByValue,
		PartOfLabel:    identity.Identifier,
		InstanceLabel:  configName,
	}
}

// ResourceAnnotations returns the annotations every apply resource carries.
func ResourceAnnotations(identity repository.Identity) map[string]string {
	return map[string]string{RepositoryAnnotation: identity.Annotation}
}

// RenderRoleBindingName is the deterministic dispatcher RoleBinding name for a config file.
func RenderRoleBindingName(identifier, configName string) string {
	return repositoryResourceName(identifier, configName, roleBindingPurpose)
}

// RenderWorkflowExecutorRoleBindingName is the deterministic workflow executor
// RoleBinding name for a config file.
func RenderWorkflowExecutorRoleBindingName(identifier, configName string) string {
	return repositoryResourceName(identifier, configName, executorPurpose)
}

// RenderSecretCopyName is the deterministic NATS Secret copy name for a config file.
func RenderSecretCopyName(identifier, configName string) string {
	return repositoryResourceName(identifier, configName, secretPurpose)
}

func repositoryResourceName(identifier, configName, purpose string) string {
	prefix := normalizeName(identifier) + "-" + normalizeName(configName)
	suffix := "-" + purpose
	full := prefix + suffix
	if len(full) <= maxNameLength {
		return full
	}

	hash := shortNameHash(full)
	maxPrefix := maxNameLength - len(suffix) - 1 - nameHashLength
	if maxPrefix <= 0 {
		return shortNameHash(full) + suffix
	}
	return strings.TrimRight(full[:maxPrefix], "-") + "-" + hash + suffix
}

func normalizeName(value string) string {
	var normalized strings.Builder
	normalized.Grow(len(value))

	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			normalized.WriteRune(char)
			continue
		}
		normalized.WriteByte('-')
	}
	return strings.Trim(normalized.String(), "-")
}

func shortNameHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:nameHashLength]
}

func hasEffectiveModel(cfg *config.Config) bool {
	for _, workflow := range sortedWorkflows(cfg) {
		if workflow.EffectiveModel != "" {
			return true
		}
	}
	return false
}

func sortedWorkflows(cfg *config.Config) []*config.Workflow {
	names := make([]string, 0, len(cfg.Triggers))
	for pattern := range cfg.Triggers {
		names = append(names, pattern)
	}
	sort.Strings(names)

	workflows := make([]*config.Workflow, 0, len(names))
	for _, pattern := range names {
		if workflow := cfg.Triggers[pattern]; workflow != nil {
			workflows = append(workflows, workflow)
		}
	}
	return workflows
}

func sortedScheduleWorkflows(cfg *config.Config) []*config.Workflow {
	expressions := make([]string, 0, len(cfg.Schedule))
	for expression := range cfg.Schedule {
		expressions = append(expressions, expression)
	}
	sort.Strings(expressions)

	workflows := make([]*config.Workflow, 0, len(expressions))
	for _, expression := range expressions {
		if workflow := cfg.Schedule[expression]; workflow != nil {
			workflows = append(workflows, workflow)
		}
	}
	return workflows
}

func workParameters() []Parameter {
	return []Parameter{
		{Name: "stream"},
		{Name: "epoch"},
		{Name: "sequence"},
		{Name: "subject"},
		{Name: "namespace"},
		{Name: "name"},
	}
}

func workArguments() []string {
	return []string{
		"{{inputs.parameters.stream}}",
		"{{inputs.parameters.epoch}}",
		"{{inputs.parameters.sequence}}",
		"{{inputs.parameters.subject}}",
		"{{inputs.parameters.namespace}}",
		"{{inputs.parameters.name}}",
		"{{retries}}",
	}
}

func workflowSynchronization(workflow *config.Workflow) *Synchronization {
	if workflow.Mutex == nil {
		return nil
	}
	return &Synchronization{Mutexes: []Mutex{{Name: *workflow.Mutex}}}
}

func retryLimit(deadLetter *config.DeadLetter) *intstr.IntOrString {
	limit := 0
	if deadLetter != nil {
		limit = deadLetter.Attempts - 1
	}
	value := intstr.FromInt(limit)
	return &value
}

func workContainer(workflow *config.Workflow, cluster *ClusterConfig, secretName string, git bool, secrets []workflowSecretMount, openCodeSecret string) *corev1.Container {
	mounts := []corev1.VolumeMount{
		{Name: "work", MountPath: "/etc/octoba/work.yaml", SubPath: WorkConfigMapKey, ReadOnly: true},
		{Name: "nats", MountPath: "/etc/octoba/nats", ReadOnly: true},
		{Name: "inputs", MountPath: "/inputs"},
		{Name: "outputs", MountPath: "/outputs"},
		{Name: "workspace", MountPath: "/workspace"},
	}
	if git {
		mounts = append(mounts, corev1.VolumeMount{Name: "git", MountPath: "/etc/octoba/git", ReadOnly: true})
	}
	if openCodeSecret != "" {
		mounts = append(mounts, corev1.VolumeMount{
			Name:      openCodeVolumeName,
			MountPath: openCodeMountPath,
			SubPath:   OpenCodeConfigKey,
			ReadOnly:  true,
		})
	}
	for _, secret := range secrets {
		mounts = append(mounts, corev1.VolumeMount{
			Name:      secret.volumeName,
			MountPath: secret.destination,
			SubPath:   secret.key,
			ReadOnly:  true,
		})
	}

	return &corev1.Container{
		Name:         "main",
		Image:        workflowImage(workflow.Image),
		Command:      []string{"octoba", "work"},
		Args:         workArguments(),
		Env:          workEnvironment(cluster, secretName),
		VolumeMounts: mounts,
	}
}

func workVolumes(workName, secretName string, git bool, secrets []workflowSecretMount, openCodeSecret string) []corev1.Volume {
	volumes := []corev1.Volume{
		{
			Name: "work",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: workName},
				},
			},
		},
		{
			Name: "nats",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: secretName},
			},
		},
		{
			Name: "inputs",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		{
			Name: "outputs",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		{
			Name: "workspace",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
	}
	if git {
		volumes = append(volumes, corev1.Volume{
			Name: "git",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: GitSecretName},
			},
		})
	}
	if openCodeSecret != "" {
		volumes = append(volumes, corev1.Volume{
			Name: openCodeVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: openCodeSecret},
			},
		})
	}
	for _, secret := range secrets {
		volumes = append(volumes, corev1.Volume{
			Name: secret.volumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: secret.secretName},
			},
		})
	}
	return volumes
}

type workflowSecretMount struct {
	volumeName  string
	secretName  string
	destination string
	key         string
}

var workVolumeNames = []string{"work", "nats", "git", openCodeVolumeName, "inputs", "outputs", "workspace"}

func workflowSecretMounts(secrets []config.Secret) []workflowSecretMount {
	used := make(map[string]struct{}, len(workVolumeNames)+len(secrets))
	for _, name := range workVolumeNames {
		used[name] = struct{}{}
	}

	mounts := make([]workflowSecretMount, 0, len(secrets))
	for _, secret := range secrets {
		mounts = append(mounts, workflowSecretMount{
			volumeName:  uniqueVolumeName(secret.Name, used),
			secretName:  secret.Name,
			destination: secret.Destination(),
			key:         secret.FileKey(),
		})
	}
	return mounts
}

func uniqueVolumeName(secretName string, used map[string]struct{}) string {
	base := truncateVolumeName(normalizeName(secretName), maxNameLength)
	if base == "" {
		base = "secret"
	}

	candidate := base
	for suffix := 2; ; suffix++ {
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}

		suffixText := fmt.Sprintf("-%d", suffix)
		candidate = truncateVolumeName(base, maxNameLength-len(suffixText)) + suffixText
	}
}

func truncateVolumeName(name string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(name) <= limit {
		return name
	}
	return strings.TrimRight(name[:limit], "-")
}

func workEnvironment(cluster *ClusterConfig, secretName string) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: bootstrap.EnvNATSURL, Value: cluster.NATS.URL},
		{Name: bootstrap.EnvNATSSecret, Value: secretName},
		{Name: bootstrap.EnvNATSAuth, Value: string(cluster.NATS.Auth)},
		{Name: bootstrap.EnvNATSTLS, Value: fmt.Sprint(cluster.NATS.TLS)},
		{Name: bootstrap.EnvNATSStream, Value: cluster.NATS.Stream},
		{Name: bootstrap.EnvNATSMaxPayload, Value: cluster.Limits.NATSPayload},
		{Name: bootstrap.EnvDispatchAttempts, Value: fmt.Sprint(cluster.Limits.DispatchAttempts)},
		{Name: bootstrap.EnvDispatchTimeout, Value: cluster.Limits.DispatchTimeout},
		{Name: bootstrap.EnvWorkflowTTL, Value: cluster.Limits.WorkflowTTL},
	}
}

func workflowImage(image *config.Image) string {
	if image == nil {
		return ""
	}
	return imageReference(image.Repository, image.Tag)
}

func workflowTTL(workflow *config.Workflow, cluster *ClusterConfig) (time.Duration, error) {
	if workflow.EffectiveTTL > 0 {
		return workflow.EffectiveTTL, nil
	}
	if workflow.TTL != "" {
		ttl, err := time.ParseDuration(workflow.TTL)
		if err != nil || ttl <= 0 {
			return 0, fmt.Errorf("ttl: invalid duration %q", workflow.TTL)
		}
		return ttl, nil
	}
	return cluster.WorkflowTTL()
}

func imageReference(repository, tag string) string {
	if tag == "" {
		return repository
	}
	return repository + ":" + tag
}
