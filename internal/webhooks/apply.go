package webhooks

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

// ApplyService creates or replaces the webhook gateway Service.
func ApplyService(ctx context.Context, services typedcorev1.ServiceInterface, desired *corev1.Service) error {
	existing, err := services.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get Service %q: %w", desired.Name, err)
		}
		if _, err := services.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Service %q: %w", desired.Name, err)
		}
		return nil
	}

	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	if updated.Spec.ClusterIP == "" {
		updated.Spec.ClusterIP = existing.Spec.ClusterIP
	}
	if len(updated.Spec.ClusterIPs) == 0 {
		updated.Spec.ClusterIPs = existing.Spec.ClusterIPs
	}
	if len(updated.Spec.IPFamilies) == 0 {
		updated.Spec.IPFamilies = existing.Spec.IPFamilies
	}
	if updated.Spec.IPFamilyPolicy == nil {
		updated.Spec.IPFamilyPolicy = existing.Spec.IPFamilyPolicy
	}
	if updated.Spec.HealthCheckNodePort == 0 {
		updated.Spec.HealthCheckNodePort = existing.Spec.HealthCheckNodePort
	}
	if _, err := services.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Service %q: %w", desired.Name, err)
	}
	return nil
}
