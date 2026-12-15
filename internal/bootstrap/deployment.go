package bootstrap

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedappsv1 "k8s.io/client-go/kubernetes/typed/apps/v1"
)

const (
	// DeploymentName is the name of the cluster-wide dispatcher Deployment.
	DeploymentName = "dispatcher"
	// ContainerName is the name of the dispatcher container.
	ContainerName = "dispatcher"
	// NATSSecretVolumeName is the name of the mounted NATS Secret volume.
	NATSSecretVolumeName = "nats"
	// NATSSecretMountPath is where the dispatcher reads its NATS credentials.
	NATSSecretMountPath = "/etc/octoba/nats"
)

const (
	// EnvNATSURL holds the NATS URL in the dispatcher environment.
	EnvNATSURL = "NATS_URL"
	// EnvNATSSecret holds the NATS Secret name in the dispatcher environment.
	EnvNATSSecret = "NATS_SECRET"
	// EnvNATSAuth holds the NATS authentication method in the dispatcher environment.
	EnvNATSAuth = "NATS_AUTH"
	// EnvNATSTLS holds the NATS TLS setting in the dispatcher environment.
	EnvNATSTLS = "NATS_TLS"
	// EnvNATSStream holds the NATS stream name in the dispatcher environment.
	EnvNATSStream = "NATS_STREAM"
	// EnvNATSMaxPayload holds the NATS payload limit in the dispatcher environment.
	EnvNATSMaxPayload = "NATS_MAX_PAYLOAD"
	// EnvDispatchAttempts holds the dispatch attempt limit in the dispatcher environment.
	EnvDispatchAttempts = "DISPATCH_ATTEMPTS"
	// EnvDispatchTimeout holds the dispatch timeout in the dispatcher environment.
	EnvDispatchTimeout = "DISPATCH_TIMEOUT"
	// EnvWorkflowTTL holds the workflow retention in the dispatcher environment.
	EnvWorkflowTTL = "WORKFLOW_TTL"
)

// RenderDeployment builds the dispatcher Deployment from the connection, limits, and image.
func RenderDeployment(namespace string, connection Connection, stream string, limits Limits, image ...string) (*appsv1.Deployment, error) {
	containerImage, err := dispatcherImage(image)
	if err != nil {
		return nil, err
	}

	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      DeploymentName,
			Namespace: namespace,
			Labels:    sharedLabels(),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: deploymentLabels()},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: deploymentLabels()},
				Spec: corev1.PodSpec{
					ServiceAccountName: ServiceAccountName,
					Volumes: []corev1.Volume{{
						Name: NATSSecretVolumeName,
						VolumeSource: corev1.VolumeSource{
							Secret: &corev1.SecretVolumeSource{SecretName: connection.Secret},
						},
					}},
					Containers: []corev1.Container{{
						Name:    ContainerName,
						Image:   containerImage,
						Command: []string{"octoba", "dispatcher"},
						Env:     deploymentEnvironment(connection, stream, limits),
						VolumeMounts: []corev1.VolumeMount{{
							Name:      NATSSecretVolumeName,
							MountPath: NATSSecretMountPath,
							ReadOnly:  true,
						}},
					}},
				},
			},
		},
	}, nil
}

// RenderDispatcherDeployment is an alias for RenderDeployment.
func RenderDispatcherDeployment(namespace string, connection Connection, stream string, limits Limits, image ...string) (*appsv1.Deployment, error) {
	return RenderDeployment(namespace, connection, stream, limits, image...)
}

// ApplyDeployment creates or replaces a Deployment.
func ApplyDeployment(ctx context.Context, deployments typedappsv1.DeploymentInterface, desired *appsv1.Deployment) error {
	existing, err := deployments.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get Deployment %q: %w", desired.Name, err)
		}
		if _, err := deployments.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Deployment %q: %w", desired.Name, err)
		}
		return nil
	}

	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	updated.Labels = mergeStringMaps(existing.Labels, updated.Labels)
	updated.Annotations = mergeStringMaps(existing.Annotations, updated.Annotations)
	updated.Finalizers = existing.Finalizers
	updated.OwnerReferences = existing.OwnerReferences
	if _, err := deployments.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Deployment %q: %w", desired.Name, err)
	}
	return nil
}

// ApplyDispatcherDeployment is an alias for ApplyDeployment.
func ApplyDispatcherDeployment(ctx context.Context, deployments typedappsv1.DeploymentInterface, desired *appsv1.Deployment) error {
	return ApplyDeployment(ctx, deployments, desired)
}

func deploymentLabels() map[string]string {
	labels := sharedLabels()
	labels["app.kubernetes.io/name"] = DeploymentName
	return labels
}

func dispatcherImage(parts []string) (string, error) {
	switch len(parts) {
	case 0:
		return "", fmt.Errorf("--image-repository and --image-tag: required")
	case 1:
		if strings.TrimSpace(parts[0]) == "" {
			return "", fmt.Errorf("--image-repository and --image-tag: required")
		}
		return parts[0], nil
	case 2:
		if strings.TrimSpace(parts[0]) == "" {
			return "", fmt.Errorf("--image-repository: required")
		}
		if strings.TrimSpace(parts[1]) == "" {
			return "", fmt.Errorf("--image-tag: required")
		}
		return parts[0] + ":" + parts[1], nil
	default:
		return "", fmt.Errorf("image: unexpected %d values", len(parts))
	}
}

func mergeStringMaps(existing, desired map[string]string) map[string]string {
	if len(existing) == 0 && len(desired) == 0 {
		return nil
	}
	merged := make(map[string]string, len(existing)+len(desired))
	for key, value := range existing {
		merged[key] = value
	}
	for key, value := range desired {
		merged[key] = value
	}
	return merged
}

func deploymentEnvironment(connection Connection, stream string, limits Limits) []corev1.EnvVar {
	payload := ""
	if limits.NATSPayload != nil {
		payload = limits.NATSPayload.String()
	}

	return []corev1.EnvVar{
		{Name: EnvNATSURL, Value: connection.URL},
		{Name: EnvNATSSecret, Value: connection.Secret},
		{Name: EnvNATSAuth, Value: string(connection.Auth)},
		{Name: EnvNATSTLS, Value: strconv.FormatBool(connection.TLS)},
		{Name: EnvNATSStream, Value: stream},
		{Name: EnvNATSMaxPayload, Value: payload},
		{Name: EnvDispatchAttempts, Value: strconv.Itoa(limits.DispatchAttempts)},
		{Name: EnvDispatchTimeout, Value: formatDuration(limits.DispatchTimeout)},
		{Name: EnvWorkflowTTL, Value: formatDuration(limits.WorkflowTTL)},
	}
}
