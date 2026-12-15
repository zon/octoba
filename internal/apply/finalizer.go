package apply

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const (
	// OctobaConfigFinalizer keeps an OctobaConfig until the controller stops
	// dispatch and deletes its consumer.
	OctobaConfigFinalizer = "octoba.io/finalizer"
	// Finalizer is an alias for OctobaConfigFinalizer.
	Finalizer = OctobaConfigFinalizer
)

// FinalizerStore adds and removes the controller finalizer on OctobaConfig
// resources.
type FinalizerStore interface {
	AddFinalizer(ctx context.Context, cfg *OctobaConfig, finalizer string) error
	RemoveFinalizer(ctx context.Context, cfg *OctobaConfig, finalizer string) error
}

// HasFinalizer reports whether a config carries the finalizer.
func HasFinalizer(cfg *OctobaConfig, finalizer string) bool {
	if cfg == nil {
		return false
	}
	for _, candidate := range cfg.Finalizers {
		if candidate == finalizer {
			return true
		}
	}
	return false
}

// AddFinalizer adds the finalizer when the config does not already carry it.
func (s *OctobaConfigStore) AddFinalizer(
	ctx context.Context,
	cfg *OctobaConfig,
	finalizer string,
) error {
	return s.updateFinalizers(ctx, cfg, false, func(finalizers []string) []string {
		if containsFinalizer(finalizers, finalizer) {
			return finalizers
		}
		return append(finalizers, finalizer)
	})
}

// RemoveFinalizer removes the finalizer from the stored config.
func (s *OctobaConfigStore) RemoveFinalizer(
	ctx context.Context,
	cfg *OctobaConfig,
	finalizer string,
) error {
	return s.updateFinalizers(ctx, cfg, true, func(finalizers []string) []string {
		return withoutFinalizer(finalizers, finalizer)
	})
}

func (s *OctobaConfigStore) updateFinalizers(
	ctx context.Context,
	cfg *OctobaConfig,
	ignoreNotFound bool,
	update func([]string) []string,
) error {
	if cfg == nil {
		return fmt.Errorf("update OctobaConfig finalizers: config is nil")
	}
	if s.Dynamic == nil {
		return fmt.Errorf(
			"update OctobaConfig %q finalizers in namespace %q: dynamic client is nil",
			cfg.Name,
			cfg.Namespace,
		)
	}

	resource := s.Dynamic.Resource(octobaConfigResource).Namespace(cfg.Namespace)
	var finalizers []string
	missing := false
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := resource.Get(ctx, cfg.Name, metav1.GetOptions{})
		if err != nil {
			if ignoreNotFound && apierrors.IsNotFound(err) {
				missing = true
				return nil
			}
			return fmt.Errorf(
				"get OctobaConfig %q in namespace %q: %w",
				cfg.Name,
				cfg.Namespace,
				err,
			)
		}

		finalizers = update(append([]string(nil), current.GetFinalizers()...))
		if equalFinalizers(current.GetFinalizers(), finalizers) {
			return nil
		}

		object := current.DeepCopy()
		object.SetFinalizers(finalizers)
		if _, err := resource.Update(ctx, object, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf(
				"update OctobaConfig %q finalizers in namespace %q: %w",
				cfg.Name,
				cfg.Namespace,
				err,
			)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !missing {
		cfg.Finalizers = finalizers
	}
	return nil
}

// AddFinalizer adds the finalizer through the store's dynamic client.
func (s *KubernetesResourceStore) AddFinalizer(
	ctx context.Context,
	cfg *OctobaConfig,
	finalizer string,
) error {
	return NewOctobaConfigStore(s.Dynamic).AddFinalizer(ctx, cfg, finalizer)
}

// RemoveFinalizer removes the finalizer through the store's dynamic client.
func (s *KubernetesResourceStore) RemoveFinalizer(
	ctx context.Context,
	cfg *OctobaConfig,
	finalizer string,
) error {
	return NewOctobaConfigStore(s.Dynamic).RemoveFinalizer(ctx, cfg, finalizer)
}

func containsFinalizer(finalizers []string, finalizer string) bool {
	for _, candidate := range finalizers {
		if candidate == finalizer {
			return true
		}
	}
	return false
}

func withoutFinalizer(finalizers []string, finalizer string) []string {
	kept := make([]string, 0, len(finalizers))
	for _, candidate := range finalizers {
		if candidate == finalizer {
			continue
		}
		kept = append(kept, candidate)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func equalFinalizers(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
