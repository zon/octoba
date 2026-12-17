package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/robfig/cron/v3"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	jsonschema "github.com/zon/octoba/internal/schema"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Ready condition reasons the controller writes.
const (
	ReasonReconciled          = "Reconciled"
	ReasonInvalid             = "Invalid"
	ReasonError               = "Error"
	ReasonMissingSecret       = "MissingSecret"
	ReasonStreamEpochChanged  = "StreamEpochChanged"
	ReasonNameConflict        = "NameConflict"
	ReasonNamespaceNotAllowed = "NamespaceNotAllowed"
)

const maxResourceBytes = 1024 * 1024

// cronWorkflowCRDName is the CustomResourceDefinition a schedule requires.
const cronWorkflowCRDName = "cronworkflows.argoproj.io"

var customResourceDefinitionResource = schema.GroupVersionResource{
	Group:    "apiextensions.k8s.io",
	Version:  "v1",
	Resource: "customresourcedefinitions",
}

// ReadyCondition returns the Ready condition on a config.
func ReadyCondition(cfg *apply.OctobaConfig) (apply.OctobaCondition, bool) {
	if cfg == nil {
		return apply.OctobaCondition{}, false
	}
	for _, condition := range cfg.Status.Conditions {
		if condition.Type == "Ready" {
			return condition, true
		}
	}
	return apply.OctobaCondition{}, false
}

// ConditionError carries the Ready reason a reconcile failure reports.
type ConditionError struct {
	Reason string
	Err    error
}

func (e *ConditionError) Error() string {
	return e.Err.Error()
}

func (e *ConditionError) Unwrap() error {
	return e.Err
}

func conditionError(reason, format string, values ...interface{}) error {
	return &ConditionError{Reason: reason, Err: fmt.Errorf(format, values...)}
}

func readyError(err error) (string, string) {
	if err == nil {
		return ReasonReconciled, ""
	}
	var condition *ConditionError
	if errors.As(err, &condition) {
		return condition.Reason, condition.Error()
	}
	var conflict *NameConflictError
	if errors.As(err, &conflict) {
		return ReasonNameConflict, conflict.Error()
	}
	return ReasonError, err.Error()
}

// SecretReader reads Secrets for the controller's validation.
type SecretReader interface {
	GetSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error)
}

// KubernetesSecretReader reads Secrets through a Kubernetes client.
type KubernetesSecretReader struct {
	Client kubernetes.Interface
}

// CRDChecker reports whether a CustomResourceDefinition is installed.
type CRDChecker interface {
	CheckCRD(ctx context.Context, name string) error
}

// KubernetesCRDChecker checks CustomResourceDefinitions through a dynamic client.
type KubernetesCRDChecker struct {
	Dynamic dynamic.Interface
}

// CheckCRD returns the Get error, including NotFound when the CRD is absent.
func (c *KubernetesCRDChecker) CheckCRD(ctx context.Context, name string) error {
	if c.Dynamic == nil {
		return fmt.Errorf("check CustomResourceDefinition %q: dynamic client is nil", name)
	}
	_, err := c.Dynamic.Resource(customResourceDefinitionResource).Get(ctx, name, metav1.GetOptions{})
	return err
}

// GetSecret returns one Secret from a namespace.
func (r *KubernetesSecretReader) GetSecret(
	ctx context.Context,
	namespace string,
	name string,
) (*corev1.Secret, error) {
	if r == nil || r.Client == nil {
		return nil, fmt.Errorf("get Secret %q in namespace %q: kubernetes client is nil", name, namespace)
	}
	return r.Client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
}

func validateNamespace(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) error {
	if cfg.Namespace == "" {
		return conditionError(ReasonNamespaceNotAllowed, "namespace is required")
	}
	for _, namespace := range cluster.RepoNamespaces {
		if namespace == cfg.Namespace {
			return nil
		}
	}
	return conditionError(
		ReasonNamespaceNotAllowed,
		"namespace %q is not in repoNamespaces %v",
		cfg.Namespace,
		cluster.RepoNamespaces,
	)
}

func validateSpec(cfg *apply.OctobaConfig) error {
	if len(cfg.Spec.Webhooks) == 0 && len(cfg.Spec.Triggers) == 0 && len(cfg.Spec.Schedule) == 0 {
		return conditionError(
			ReasonInvalid,
			"spec: at least one webhook, trigger, or schedule is required",
		)
	}
	if err := validateWebhooks(cfg); err != nil {
		return err
	}
	if err := validateGit(cfg); err != nil {
		return err
	}
	if err := validateSchemas(cfg); err != nil {
		return err
	}

	names := make(map[string]string, len(cfg.Spec.Triggers)+len(cfg.Spec.Schedule))
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		field := fmt.Sprintf("spec.triggers[%d]", index)
		if err := validateWorkflowName(field, workflow.Name, config.MaxWorkflowNameLength); err != nil {
			return err
		}
		if err := recordWorkflowName(names, field, workflow.Name); err != nil {
			return err
		}
	}
	for index := range cfg.Spec.Schedule {
		workflow := &cfg.Spec.Schedule[index]
		field := fmt.Sprintf("spec.schedule[%d]", index)
		if err := validateWorkflowName(field, workflow.Name, config.MaxScheduleNameLength); err != nil {
			return err
		}
		if err := recordWorkflowName(names, field, workflow.Name); err != nil {
			return err
		}
		if err := validateSchedule(field, workflow); err != nil {
			return err
		}
	}
	return nil
}

func validateWebhooks(cfg *apply.OctobaConfig) error {
	for index := range cfg.Spec.Webhooks {
		webhook := &cfg.Spec.Webhooks[index]
		field := fmt.Sprintf("spec.webhooks[%d]", index)
		if webhook.Subject == "" {
			return conditionError(ReasonInvalid, "%s.subject: required", field)
		}
		if err := config.ValidateWebhookSubject(webhook.Subject); err != nil {
			return conditionError(ReasonInvalid, "%s.subject: %v", field, err)
		}
		events, err := config.NormalizeWebhookEvents(webhook.Events, field+".events")
		if err != nil {
			return conditionError(ReasonInvalid, "%v", err)
		}
		webhook.Events = events
		if err := config.ValidateWebhookFilters(webhook.Filters, field+".filters"); err != nil {
			return conditionError(ReasonInvalid, "%v", err)
		}
	}
	return nil
}

func validateGit(cfg *apply.OctobaConfig) error {
	if cfg.Spec.Git == nil {
		return nil
	}
	user := cfg.Spec.Git.User
	if err := user.Resolve("spec.git.user"); err != nil {
		return conditionError(ReasonInvalid, "%v", err)
	}
	return nil
}

func validateSchemas(cfg *apply.OctobaConfig) error {
	names := make([]string, 0, len(cfg.Spec.Schemas))
	for name := range cfg.Spec.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if _, err := jsonschema.Compile(name, cfg.Spec.Schemas[name]); err != nil {
			return conditionError(ReasonInvalid, "spec.schemas[%q]: %v", name, err)
		}
	}

	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		if err := validateWorkflowSchemaReferences(
			fmt.Sprintf("spec.triggers[%d]", index),
			workflow,
			cfg.Spec.Schemas,
			true,
		); err != nil {
			return err
		}
	}
	for index := range cfg.Spec.Schedule {
		workflow := &cfg.Spec.Schedule[index]
		if err := validateWorkflowSchemaReferences(
			fmt.Sprintf("spec.schedule[%d]", index),
			workflow,
			cfg.Spec.Schemas,
			false,
		); err != nil {
			return err
		}
	}
	return nil
}

func validateWorkflowSchemaReferences(
	field string,
	workflow *apply.OctobaWorkflow,
	schemas map[string]map[string]any,
	input bool,
) error {
	if input && workflow.Input != nil {
		if err := validateSchemaReference(schemas, field+".input.schema", workflow.Input.Schema); err != nil {
			return err
		}
	}
	for index, output := range workflow.Out {
		outputField := fmt.Sprintf("%s.out[%d].schema", field, index)
		if err := validateSchemaReference(schemas, outputField, output.Schema); err != nil {
			return err
		}
		if output.Fanout && output.Schema != "" {
			if document, ok := schemas[output.Schema]; ok {
				if err := config.ValidateFanoutSchema(output.Schema, document); err != nil {
					return conditionError(ReasonInvalid, "%s: %v", outputField, err)
				}
			}
		}
	}
	return nil
}

func validateSchemaReference(schemas map[string]map[string]any, field, name string) error {
	if name == "" {
		return nil
	}
	if _, ok := schemas[name]; ok {
		return nil
	}
	return conditionError(ReasonInvalid, "%s: schema %q is not defined in spec.schemas", field, name)
}

func validateWorkflowName(field, name string, limit int) error {
	if strings.TrimSpace(name) == "" {
		return conditionError(ReasonInvalid, "%s.name: required", field)
	}
	if len(name) > limit {
		return conditionError(
			ReasonInvalid,
			"%s.name: %q is longer than %d characters",
			field,
			name,
			limit,
		)
	}
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return conditionError(
			ReasonInvalid,
			"%s.name: %q is not a valid workflow name: %s",
			field,
			name,
			strings.Join(errs, ", "),
		)
	}
	return nil
}

func recordWorkflowName(names map[string]string, field, name string) error {
	key := strings.TrimSpace(name)
	previous, ok := names[key]
	if !ok {
		names[key] = field
		return nil
	}
	return conditionError(
		ReasonInvalid,
		"%s.name: %q is already used by %s; set an explicit name",
		field,
		name,
		previous,
	)
}

func validateSchedule(field string, workflow *apply.OctobaWorkflow) error {
	if strings.TrimSpace(workflow.Cron) == "" {
		return conditionError(ReasonInvalid, "%s.cron: required", field)
	}
	if _, err := cron.ParseStandard(workflow.Cron); err != nil {
		return conditionError(
			ReasonInvalid,
			"%s.cron: invalid cron expression %q: %v",
			field,
			workflow.Cron,
			err,
		)
	}
	if len(workflow.Subjects) > 0 {
		return conditionError(ReasonInvalid, "%s.subjects: must not be set on a schedule", field)
	}
	if workflow.Input != nil {
		return conditionError(ReasonInvalid, "%s.input: must not be set on a schedule", field)
	}
	return validateScheduleInputs(field, workflow)
}

func validateScheduleInputs(field string, workflow *apply.OctobaWorkflow) error {
	if mapping := firstInputMapping(workflow.Prompt); mapping != "" {
		return conditionError(
			ReasonInvalid,
			"%s.prompt: input mapping {{%s}} is not allowed",
			field,
			mapping,
		)
	}
	for index, value := range workflow.Command {
		if mapping := firstInputMapping(value); mapping != "" {
			return conditionError(
				ReasonInvalid,
				"%s.command[%d]: input mapping {{%s}} is not allowed",
				field,
				index,
				mapping,
			)
		}
	}
	for index, value := range workflow.Args {
		if mapping := firstInputMapping(value); mapping != "" {
			return conditionError(
				ReasonInvalid,
				"%s.args[%d]: input mapping {{%s}} is not allowed",
				field,
				index,
				mapping,
			)
		}
	}
	for index, output := range workflow.Out {
		if mapping := firstInputMapping(output.Default); mapping != "" {
			return conditionError(
				ReasonInvalid,
				"%s.out[%d].default: input mapping {{%s}} is not allowed",
				field,
				index,
				mapping,
			)
		}
	}
	return nil
}

func firstInputMapping(value string) string {
	start := strings.Index(value, "{{")
	if start < 0 {
		return ""
	}
	value = value[start+2:]
	end := strings.Index(value, "}}")
	if end < 0 {
		return ""
	}
	return value[:end]
}

func validateCronWorkflowCRD(ctx context.Context, cfg *apply.OctobaConfig, checker CRDChecker) error {
	if len(cfg.Spec.Schedule) == 0 {
		return nil
	}
	if checker == nil {
		return fmt.Errorf("check CronWorkflow CRD %q: CRD checker is nil", cronWorkflowCRDName)
	}
	err := checker.CheckCRD(ctx, cronWorkflowCRDName)
	if apierrors.IsNotFound(err) {
		return conditionError(
			ReasonInvalid,
			"CronWorkflow CRD %q is not installed; install Argo Workflows with the CronWorkflow CRD",
			cronWorkflowCRDName,
		)
	}
	if err != nil {
		return fmt.Errorf("get CustomResourceDefinition %q: %w", cronWorkflowCRDName, err)
	}
	return nil
}

func validateSecrets(ctx context.Context, cfg *apply.OctobaConfig, reader SecretReader) error {
	if reader == nil {
		return conditionError(ReasonInvalid, "validate Secrets: Secret reader is nil")
	}
	if _, err := requiredSecret(ctx, reader, cfg.Namespace, apply.NATSSecretName, "NATS"); err != nil {
		return err
	}
	if err := validateGitSecret(ctx, cfg, reader); err != nil {
		return err
	}
	for index := range cfg.Spec.Triggers {
		if err := validateWorkflowSecrets(ctx, cfg, reader, &cfg.Spec.Triggers[index]); err != nil {
			return err
		}
	}
	for index := range cfg.Spec.Schedule {
		if err := validateWorkflowSecrets(ctx, cfg, reader, &cfg.Spec.Schedule[index]); err != nil {
			return err
		}
	}
	if cfg.Spec.OpenCodeSecret != "" {
		if _, err := requiredSecret(
			ctx,
			reader,
			cfg.Namespace,
			cfg.Spec.OpenCodeSecret,
			"OpenCode",
		); err != nil {
			return err
		}
	}
	return nil
}

func validateWorkflowSecrets(
	ctx context.Context,
	cfg *apply.OctobaConfig,
	reader SecretReader,
	workflow *apply.OctobaWorkflow,
) error {
	for _, mount := range workflowSecrets(cfg, workflow) {
		secret, err := requiredSecret(ctx, reader, cfg.Namespace, mount.Name, "workflow "+workflow.Name)
		if err != nil {
			return err
		}
		key := mount.FileKey()
		if key == "" {
			continue
		}
		if _, ok := secret.Data[key]; !ok {
			return conditionError(
				ReasonMissingSecret,
				"workflow %q: Secret %q in namespace %q is missing key %q",
				workflow.Name,
				mount.Name,
				cfg.Namespace,
				key,
			)
		}
	}
	return nil
}

func validateGitSecret(ctx context.Context, cfg *apply.OctobaConfig, reader SecretReader) error {
	if len(cfg.Spec.Repos) == 0 {
		return nil
	}

	needsSSH := false
	needsHTTPS := false
	for _, repo := range cfg.Spec.Repos {
		_, transport, err := repo.CloneURL()
		if err != nil {
			return conditionError(ReasonInvalid, "spec.repos: repository %q: %v", repo.URI, err)
		}
		if transport == config.HTTPSTransport {
			needsHTTPS = true
			continue
		}
		needsSSH = true
	}

	secret, err := requiredSecret(ctx, reader, cfg.Namespace, apply.GitSecretName, "repositories")
	if err != nil {
		return err
	}
	if needsSSH {
		if _, ok := secret.Data[apply.GitPrivateKey]; !ok {
			return conditionError(
				ReasonMissingSecret,
				"Secret %q in namespace %q is missing key %q",
				apply.GitSecretName,
				cfg.Namespace,
				apply.GitPrivateKey,
			)
		}
	}
	if needsHTTPS {
		for _, key := range []string{apply.GitHubAppID, apply.GitHubAppPrivateKey} {
			if _, ok := secret.Data[key]; ok {
				continue
			}
			return conditionError(
				ReasonMissingSecret,
				"Secret %q in namespace %q is missing key %q",
				apply.GitSecretName,
				cfg.Namespace,
				key,
			)
		}
	}
	return nil
}

func requiredSecret(
	ctx context.Context,
	reader SecretReader,
	namespace string,
	name string,
	purpose string,
) (*corev1.Secret, error) {
	secret, err := reader.GetSecret(ctx, namespace, name)
	if err == nil {
		return secret, nil
	}
	if apierrors.IsNotFound(err) {
		return nil, conditionError(
			ReasonMissingSecret,
			"%s: Secret %q is missing from namespace %q",
			purpose,
			name,
			namespace,
		)
	}
	return nil, fmt.Errorf("get Secret %q in namespace %q: %w", name, namespace, err)
}

func validateResourceSizes(cfg *apply.OctobaConfig, rendered *Resources) error {
	if cfg != nil {
		if err := validateSchemaSize(cfg); err != nil {
			return err
		}
	}
	if rendered == nil {
		return nil
	}
	for _, template := range rendered.WorkflowTemplates {
		if err := validateResourceSize(template.Namespace, apply.WorkflowTemplateKind, template.Name, template); err != nil {
			return err
		}
	}
	for _, configMap := range rendered.WorkConfigMaps {
		if err := validateResourceSize(configMap.Namespace, apply.ConfigMapKind, configMap.Name, configMap); err != nil {
			return err
		}
	}
	return nil
}

func validateSchemaSize(cfg *apply.OctobaConfig) error {
	data, err := json.Marshal(cfg.Spec.Schemas)
	if err != nil {
		return conditionError(
			ReasonInvalid,
			"spec.schemas in OctobaConfig %q in namespace %q: encode: %v",
			cfg.Name,
			cfg.Namespace,
			err,
		)
	}
	if len(data) <= maxResourceBytes {
		return nil
	}
	return conditionError(
		ReasonInvalid,
		"spec.schemas in OctobaConfig %q in namespace %q is %d bytes, above the %d byte limit",
		cfg.Name,
		cfg.Namespace,
		len(data),
		maxResourceBytes,
	)
}

func validateResourceSize(namespace, kind, name string, object interface{}) error {
	data, err := json.Marshal(object)
	if err != nil {
		return conditionError(ReasonInvalid, "%s %q in namespace %q: encode: %v", kind, name, namespace, err)
	}
	if len(data) <= maxResourceBytes {
		return nil
	}
	return conditionError(
		ReasonInvalid,
		"%s %q in namespace %q is %d bytes, above the %d byte limit",
		kind,
		name,
		namespace,
		len(data),
		maxResourceBytes,
	)
}
