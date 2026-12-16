package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/zon/octoba/internal/apply"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
)

// StatusStore writes the controller-owned status of an OctobaConfig.
type StatusStore interface {
	UpdateStatus(ctx context.Context, cfg *apply.OctobaConfig) error
}

// KubernetesStatusStore writes status through a dynamic Kubernetes client.
type KubernetesStatusStore struct {
	Dynamic dynamic.Interface
}

// UpdateStatus writes the status when it differs from the stored status.
func (s *KubernetesStatusStore) UpdateStatus(ctx context.Context, cfg *apply.OctobaConfig) error {
	if cfg == nil {
		return fmt.Errorf("update OctobaConfig status: config is nil")
	}
	if s.Dynamic == nil {
		return fmt.Errorf("update OctobaConfig %q status: dynamic client is nil", cfg.Name)
	}

	resource := s.Dynamic.Resource(octobaConfigResource).Namespace(cfg.Namespace)
	current, err := resource.Get(ctx, cfg.Name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get OctobaConfig %q in namespace %q: %w", cfg.Name, cfg.Namespace, err)
	}

	var stored apply.OctobaConfigStatus
	if raw, ok := current.Object["status"]; ok && raw != nil {
		data, err := json.Marshal(raw)
		if err != nil {
			return fmt.Errorf("decode OctobaConfig %q status: %w", cfg.Name, err)
		}
		if err := json.Unmarshal(data, &stored); err != nil {
			return fmt.Errorf("decode OctobaConfig %q status: %w", cfg.Name, err)
		}
	}
	if reflect.DeepEqual(stored, cfg.Status) {
		return nil
	}

	data, err := json.Marshal(&cfg.Status)
	if err != nil {
		return fmt.Errorf("encode OctobaConfig %q status: %w", cfg.Name, err)
	}
	status := map[string]interface{}{}
	if err := json.Unmarshal(data, &status); err != nil {
		return fmt.Errorf("encode OctobaConfig %q status: %w", cfg.Name, err)
	}

	object := current.DeepCopy()
	object.Object["status"] = status
	if _, err := resource.UpdateStatus(ctx, object, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update OctobaConfig %q status in namespace %q: %w", cfg.Name, cfg.Namespace, err)
	}
	return nil
}

func newReadyCondition(
	cfg *apply.OctobaConfig,
	reason string,
	message string,
) apply.OctobaCondition {
	status := "False"
	if reason == ReasonReconciled {
		status = "True"
	}

	transition := metav1.Now()
	if previous, ok := ReadyCondition(cfg); ok &&
		previous.Status == status &&
		previous.Reason == reason {
		transition = previous.LastTransitionTime
	}

	return apply.OctobaCondition{
		Type:               "Ready",
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: transition,
		ObservedGeneration: cfg.Generation,
	}
}
