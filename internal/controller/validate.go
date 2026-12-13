package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Ready condition reasons the controller writes.
const (
	ReasonReconciled          = "Reconciled"
	ReasonInvalid             = "Invalid"
	ReasonMissingSecret       = "MissingSecret"
	ReasonStreamEpochChanged  = "StreamEpochChanged"
	ReasonNameConflict        = "NameConflict"
	ReasonNamespaceNotAllowed = "NamespaceNotAllowed"
)

const maxResourceBytes = 1024 * 1024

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
	return ReasonInvalid, err.Error()
}

// SecretReader reads Secrets for the controller's validation.
type SecretReader interface {
	GetSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error)
}

// KubernetesSecretReader reads Secrets through a Kubernetes client.
type KubernetesSecretReader struct {
	Client kubernetes.Interface
}

// GetSecret returns one Secret from a namespace.
func (r *KubernetesSecretReader) GetSecret(
	ctx context.Context,
	namespace string,
	name string,
) (*corev1.Secret, error) {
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
	if len(cfg.Spec.Triggers) == 0 && len(cfg.Spec.Schedule) == 0 {
		return conditionError(ReasonInvalid, "spec: at least one trigger or schedule is required")
	}

	names := make(map[string]int, len(cfg.Spec.Triggers))
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		field := fmt.Sprintf("spec.triggers[%d]", index)
		if strings.TrimSpace(workflow.Name) == "" {
			return conditionError(ReasonInvalid, "%s.name: required", field)
		}
		if previous, ok := names[workflow.Name]; ok {
			return conditionError(
				ReasonInvalid,
				"%s.name: %q is already used by spec.triggers[%d]",
				field,
				workflow.Name,
				previous,
			)
		}
		names[workflow.Name] = index
	}
	return nil
}

func validateSecrets(ctx context.Context, cfg *apply.OctobaConfig, reader SecretReader) error {
	if reader == nil {
		return nil
	}
	if _, err := requiredSecret(ctx, reader, cfg.Namespace, apply.NATSSecretName, "NATS"); err != nil {
		return err
	}
	if err := validateGitSecret(ctx, cfg, reader); err != nil {
		return err
	}
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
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

func validateResourceSizes(rendered *Resources) error {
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
