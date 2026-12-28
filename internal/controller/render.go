// Package controller reconciles OctobaConfig resources into Kubernetes and
// NATS resources and runs the combined controller and dispatch service.
package controller

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	// ManagedByValue marks every resource the controller manages.
	ManagedByValue = "Octoba"

	openCodeVolumeName = "opencode"
	openCodeMountPath  = "/etc/opencode/opencode.json"
)

var workVolumeNames = []string{"work", "nats", "git", openCodeVolumeName, "inputs", "outputs", "workspace"}

// Resources are the generated resources for one OctobaConfig.
type Resources struct {
	WorkflowTemplates []*apply.WorkflowTemplate
	WorkConfigMaps    []*corev1.ConfigMap
	CronWorkflows     []*apply.CronWorkflow
}

// WorkflowResources is the generated resource set for one config.
type WorkflowResources = Resources

// ResourceLabels returns the standard labels for a generated resource.
func ResourceLabels(cfg *apply.OctobaConfig) map[string]string {
	return map[string]string{
		apply.ManagedByLabel: ManagedByValue,
		apply.PartOfLabel:    identifier(cfg),
		apply.InstanceLabel:  instance(cfg),
	}
}

// ResourceAnnotations returns the repository annotation for a generated resource.
func ResourceAnnotations(cfg *apply.OctobaConfig) map[string]string {
	repository := repositoryAnnotation(cfg)
	if repository == "" {
		return nil
	}
	return map[string]string{apply.RepositoryAnnotation: repository}
}

// RenderResources renders the WorkflowTemplates, work ConfigMaps, and
// CronWorkflows for an OctobaConfig.
func RenderResources(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) (*Resources, error) {
	if cfg == nil {
		return nil, fmt.Errorf("render OctobaConfig resources: config is nil")
	}
	if cluster == nil {
		return nil, fmt.Errorf("render OctobaConfig resources: cluster config is nil")
	}

	resources := &Resources{}
	if err := renderTriggers(cfg, cluster, resources); err != nil {
		return nil, err
	}
	if err := renderSchedules(cfg, cluster, resources); err != nil {
		return nil, err
	}
	return resources, nil
}

func renderTriggers(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig, resources *Resources) error {
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		template, err := renderWorkflowTemplate(cfg, workflow, cluster, false)
		if err != nil {
			return fmt.Errorf("workflow %q: %w", workflow.Name, err)
		}
		resources.WorkflowTemplates = append(resources.WorkflowTemplates, template)
		workConfigMap, err := renderWorkConfigMap(cfg, workflow)
		if err != nil {
			return fmt.Errorf("workflow %q: %w", workflow.Name, err)
		}
		resources.WorkConfigMaps = append(resources.WorkConfigMaps, workConfigMap)
	}
	return nil
}

func renderSchedules(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig, resources *Resources) error {
	for index := range cfg.Spec.Schedule {
		workflow := &cfg.Spec.Schedule[index]
		template, err := renderWorkflowTemplate(cfg, workflow, cluster, true)
		if err != nil {
			return fmt.Errorf("schedule %q: %w", workflow.Name, err)
		}
		resources.WorkflowTemplates = append(resources.WorkflowTemplates, template)
		workConfigMap, err := renderWorkConfigMap(cfg, workflow)
		if err != nil {
			return fmt.Errorf("schedule %q: %w", workflow.Name, err)
		}
		resources.WorkConfigMaps = append(resources.WorkConfigMaps, workConfigMap)
		resources.CronWorkflows = append(resources.CronWorkflows, renderCronWorkflow(cfg, workflow))
	}
	return nil
}

// RenderWorkflowResources renders the WorkflowTemplates, work ConfigMaps, and
// CronWorkflows for an OctobaConfig.
func RenderWorkflowResources(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) (*Resources, error) {
	return RenderResources(cfg, cluster)
}

func renderWorkflowTemplate(
	cfg *apply.OctobaConfig,
	workflow *apply.OctobaWorkflow,
	cluster *apply.ClusterConfig,
	schedule bool,
) (*apply.WorkflowTemplate, error) {
	if workflow == nil {
		return nil, fmt.Errorf("workflow is nil")
	}
	if workflow.Name == "" {
		return nil, fmt.Errorf("name is required")
	}

	ttl, err := workflowTTL(workflow, cluster)
	if err != nil {
		return nil, err
	}
	if ttl < time.Second || ttl/time.Second > math.MaxInt32 {
		return nil, fmt.Errorf("ttl: duration %s is out of range", ttl)
	}
	ttlSeconds := int32(ttl / time.Second)
	secrets := workflowSecrets(cfg, workflow)
	mounts := workflowSecretMounts(secrets)
	git := len(cfg.Spec.Repos) > 0
	image := workflowImage(cfg, workflow)
	parameters := workParameters()
	arguments := workArguments()
	if schedule {
		parameters = scheduleParameters()
		arguments = scheduleArguments()
	}

	template := &apply.WorkflowTemplate{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apply.WorkflowTemplateAPIVersion,
			Kind:       apply.WorkflowTemplateKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:            workflow.Name,
			Namespace:       cfg.Namespace,
			Labels:          ResourceLabels(cfg),
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
		Spec: apply.WorkflowTemplateSpec{
			Arguments:       &apply.Arguments{Parameters: parameters},
			Entrypoint:      "main",
			Synchronization: workflowSynchronization(workflow),
			TTLStrategy: &apply.TTLStrategy{
				SecondsAfterCompletion: &ttlSeconds,
			},
			Templates: []apply.Template{{
				Name:   "main",
				Inputs: apply.Inputs{Parameters: parameters},
				RetryStrategy: &apply.RetryStrategy{
					Limit:       retryLimit(workflow.DeadLetter),
					RetryPolicy: "OnFailure",
					Expression:  "asInt(lastRetry.exitCode) != 3",
				},
				Container: workContainer(
					image,
					cluster,
					git,
					mounts,
					cfg.Spec.OpenCodeSecret,
					arguments,
				),
				Volumes: workVolumes(workflow.Name+"-work", git, mounts, cfg.Spec.OpenCodeSecret),
			}},
		},
	}
	return template, nil
}

func renderWorkConfigMap(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) (*corev1.ConfigMap, error) {
	labels := ResourceLabels(cfg)
	labels[apply.ComponentLabel] = apply.WorkComponent

	attempts := 1
	if workflow.DeadLetter != nil {
		attempts = workflow.DeadLetter.Attempts
	}
	model := effectiveModel(cfg, workflow)
	command, args := workCommand(workflow, model)
	git, err := resolvedGit(cfg)
	if err != nil {
		return nil, fmt.Errorf("resolve git identity: %w", err)
	}
	data, err := yaml.Marshal(apply.WorkConfig{
		Command:    command,
		Args:       args,
		Repos:      cfg.Spec.Repos,
		Git:        &git,
		Input:      workflow.Input,
		Schemas:    workflowSchemas(cfg, workflow),
		Out:        workflow.Out,
		DeadLetter: workflow.DeadLetter,
		Model:      model,
		Attempts:   attempts,
		Cron:       workflow.Cron,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal work config for %q: %w", workflow.Name, err)
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            workflow.Name + "-work",
			Namespace:       cfg.Namespace,
			Labels:          labels,
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
		Data: map[string]string{apply.WorkConfigMapKey: string(data)},
	}, nil
}

func resolvedGit(cfg *apply.OctobaConfig) (config.Git, error) {
	git := config.Git{}
	if cfg.Spec.Git != nil {
		git = *cfg.Spec.Git
	}
	if err := git.User.Resolve("spec.git.user"); err != nil {
		return config.Git{}, err
	}
	return git, nil
}

func workflowSchemas(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) map[string]map[string]any {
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
		if document, ok := cfg.Spec.Schemas[name]; ok {
			schemas[name] = document
		}
	}
	return schemas
}

func renderCronWorkflow(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) *apply.CronWorkflow {
	labels := ResourceLabels(cfg)
	labels[apply.ComponentLabel] = apply.ScheduleComponent
	schedule, timezone := scheduleWithTimezone(workflow.Cron)

	return &apply.CronWorkflow{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apply.CronWorkflowAPIVersion,
			Kind:       apply.CronWorkflowKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:            workflow.Name,
			Namespace:       cfg.Namespace,
			Labels:          labels,
			Annotations:     ResourceAnnotations(cfg),
			OwnerReferences: []metav1.OwnerReference{ownerReference(cfg)},
		},
		Spec: apply.CronWorkflowSpec{
			Schedules:         []string{schedule},
			Timezone:          timezone,
			ConcurrencyPolicy: apply.CronWorkflowConcurrencyPolicy,
			WorkflowSpec: apply.CronWorkflowWorkflowSpec{
				WorkflowTemplateRef: &apply.WorkflowTemplateRef{Name: workflow.Name},
				Arguments: &apply.Arguments{Parameters: []apply.Parameter{
					{Name: "namespace", Value: cfg.Namespace},
					{Name: "name", Value: workflow.Name},
				}},
			},
		},
	}
}

func scheduleWithTimezone(cron string) (string, string) {
	for _, prefix := range []string{"TZ=", "CRON_TZ="} {
		if !strings.HasPrefix(cron, prefix) {
			continue
		}
		rest := cron[len(prefix):]
		index := strings.IndexByte(rest, ' ')
		if index == -1 {
			return cron, apply.CronWorkflowTimezone
		}
		return strings.TrimSpace(rest[index+1:]), rest[:index]
	}
	return cron, apply.CronWorkflowTimezone
}

func workCommand(workflow *apply.OctobaWorkflow, model string) ([]string, []string) {
	if workflow.Prompt == "" {
		return workflow.Command, workflow.Args
	}

	command := []string{"opencode", "run"}
	if model == "" {
		return command, []string{workflow.Prompt}
	}
	return command, []string{"--model", model, workflow.Prompt}
}

func workContainer(
	image string,
	cluster *apply.ClusterConfig,
	git bool,
	secrets []workflowSecretMount,
	openCodeSecret string,
	arguments []string,
) *corev1.Container {
	mounts := []corev1.VolumeMount{
		{Name: "work", MountPath: "/etc/octoba/work.yaml", SubPath: apply.WorkConfigMapKey, ReadOnly: true},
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
			SubPath:   apply.OpenCodeConfigKey,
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
		Image:        image,
		Command:      []string{"octoba", "work"},
		Args:         arguments,
		Env:          workEnvironment(cluster),
		VolumeMounts: mounts,
	}
}

func workVolumes(
	workName string,
	git bool,
	secrets []workflowSecretMount,
	openCodeSecret string,
) []corev1.Volume {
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
				Secret: &corev1.SecretVolumeSource{SecretName: apply.NATSSecretName},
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
				Secret: &corev1.SecretVolumeSource{SecretName: apply.GitSecretName},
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

func workParameters() []apply.Parameter {
	return []apply.Parameter{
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

func scheduleParameters() []apply.Parameter {
	return []apply.Parameter{
		{Name: "namespace"},
		{Name: "name"},
	}
}

func scheduleArguments() []string {
	return []string{
		"{{workflow.name}}",
		"{{inputs.parameters.namespace}}",
		"{{inputs.parameters.name}}",
		"{{retries}}",
	}
}

func workflowSynchronization(workflow *apply.OctobaWorkflow) *apply.Synchronization {
	if workflow.Mutex == "" {
		return nil
	}
	return &apply.Synchronization{Mutexes: []apply.Mutex{{Name: workflow.Mutex}}}
}

func retryLimit(deadLetter *config.DeadLetter) *intstr.IntOrString {
	limit := 0
	if deadLetter != nil {
		limit = deadLetter.Attempts - 1
	}
	value := intstr.FromInt(limit)
	return &value
}

func workEnvironment(cluster *apply.ClusterConfig) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: bootstrap.EnvNATSURL, Value: cluster.NATS.URL},
		{Name: bootstrap.EnvNATSSecret, Value: apply.NATSSecretName},
		{Name: bootstrap.EnvNATSAuth, Value: string(cluster.NATS.Auth)},
		{Name: bootstrap.EnvNATSTLS, Value: fmt.Sprint(cluster.NATS.TLS)},
		{Name: bootstrap.EnvNATSStream, Value: cluster.NATS.Stream},
		{Name: bootstrap.EnvNATSMaxPayload, Value: cluster.Limits.NATSPayload},
		{Name: bootstrap.EnvDispatchAttempts, Value: fmt.Sprint(cluster.Limits.DispatchAttempts)},
		{Name: bootstrap.EnvDispatchTimeout, Value: cluster.Limits.DispatchTimeout},
		{Name: bootstrap.EnvWorkflowTTL, Value: cluster.Limits.WorkflowTTL},
	}
}

func workflowImage(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) string {
	image := workflow.Image
	if image == nil {
		image = cfg.Spec.Image
	}
	if image == nil {
		return ""
	}
	if image.Tag == "" {
		return image.Repository
	}
	return image.Repository + ":" + image.Tag
}

func effectiveModel(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) string {
	if workflow.Model != "" {
		return workflow.Model
	}
	return cfg.Spec.Model
}

func workflowTTL(workflow *apply.OctobaWorkflow, cluster *apply.ClusterConfig) (time.Duration, error) {
	if workflow.TTL != "" {
		ttl, err := time.ParseDuration(workflow.TTL)
		if err != nil || ttl <= 0 {
			return 0, fmt.Errorf("ttl: invalid duration %q", workflow.TTL)
		}
		return ttl, nil
	}
	return cluster.WorkflowTTL()
}

func workflowSecrets(cfg *apply.OctobaConfig, workflow *apply.OctobaWorkflow) []config.Secret {
	if len(workflow.Secrets) > 0 {
		return workflow.Secrets
	}
	return cfg.Spec.Secrets
}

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

type workflowSecretMount struct {
	volumeName  string
	secretName  string
	destination string
	key         string
}

func uniqueVolumeName(secretName string, used map[string]struct{}) string {
	base := truncateVolumeName(normalizeName(secretName), 63)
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
		candidate = truncateVolumeName(base, 63-len(suffixText)) + suffixText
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

func ownerReference(cfg *apply.OctobaConfig) metav1.OwnerReference {
	controller := true
	return metav1.OwnerReference{
		APIVersion: apply.OctobaConfigAPIVersion,
		Kind:       apply.OctobaConfigKind,
		Name:       cfg.Name,
		UID:        cfg.UID,
		Controller: &controller,
	}
}

func identifier(cfg *apply.OctobaConfig) string {
	if value := cfg.Labels[apply.PartOfLabel]; value != "" {
		return value
	}
	return cfg.Name
}

func instance(cfg *apply.OctobaConfig) string {
	if value := cfg.Labels[apply.InstanceLabel]; value != "" {
		return value
	}
	return "config"
}

func repositoryAnnotation(cfg *apply.OctobaConfig) string {
	return cfg.Annotations[apply.RepositoryAnnotation]
}
