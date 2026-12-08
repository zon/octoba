//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"
)

// waitForOctobaConfigStatus waits until the controller records the dispatch
// state on the OctobaConfig.
func waitForOctobaConfigStatus(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	timeout time.Duration,
) (apply.OctobaConfigStatus, error) {
	var status apply.OctobaConfigStatus
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		config, err := client.Resource(octobaConfigResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		current, err := octobaConfigStatus(config)
		if err != nil {
			return false, err
		}
		status = current
		return status.Consumer != "" && status.Epoch != "" && status.Resume > 0 && len(status.Patterns) > 0, nil
	})
	if err != nil {
		return apply.OctobaConfigStatus{}, fmt.Errorf(
			"wait for OctobaConfig %q status in namespace %q: %w",
			name,
			namespace,
			err,
		)
	}
	return status, nil
}

func octobaConfigStatus(config *unstructured.Unstructured) (apply.OctobaConfigStatus, error) {
	var status apply.OctobaConfigStatus
	if config == nil {
		return status, fmt.Errorf("read OctobaConfig status: config is nil")
	}

	raw, found, err := unstructured.NestedMap(config.Object, "status")
	if err != nil {
		return status, fmt.Errorf("read OctobaConfig %q status: %w", config.GetName(), err)
	}
	if !found {
		return status, nil
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &status); err != nil {
		return status, fmt.Errorf("decode OctobaConfig %q status: %w", config.GetName(), err)
	}
	return status, nil
}

func touchOctobaConfig(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	resource := e2eCluster.dynamic.Resource(octobaConfigResource).Namespace(namespace)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		config, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		annotations := config.GetAnnotations()
		if annotations == nil {
			annotations = make(map[string]string)
		}
		annotations["octoba.io/replay"] = "trigger"
		config.SetAnnotations(annotations)
		_, err = resource.Update(ctx, config, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		t.Fatalf("update OctobaConfig %q to trigger reconcile: %v", name, err)
	}
}

func assertOctobaConfigMissing(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	_, err := e2eCluster.dynamic.Resource(octobaConfigResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		t.Errorf("OctobaConfig %q still exists in namespace %q", name, namespace)
		return
	}
	if !apierrors.IsNotFound(err) {
		t.Errorf("get OctobaConfig %q in namespace %q: %v", name, namespace, err)
	}
}
