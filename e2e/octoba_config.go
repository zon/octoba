//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	corev1 "k8s.io/api/core/v1"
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
	var last error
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
			last = err
			return false, nil
		}
		last = nil
		status = current
		return octobaConfigReady(config, status) &&
			status.Consumer != "" && status.Epoch != "" && status.Resume > 0 && len(status.Patterns) > 0, nil
	})
	if err != nil {
		if last != nil {
			return apply.OctobaConfigStatus{}, fmt.Errorf(
				"wait for OctobaConfig %q status in namespace %q: %w (last decode error: %v)",
				name,
				namespace,
				err,
				last,
			)
		}
		return apply.OctobaConfigStatus{}, fmt.Errorf(
			"wait for OctobaConfig %q status in namespace %q: %w (last status: consumer %q, epoch %q, resume %d, patterns %v)",
			name,
			namespace,
			err,
			status.Consumer,
			status.Epoch,
			status.Resume,
			status.Patterns,
		)
	}
	return status, nil
}

// waitForOctobaConfigReady waits until the controller reports Ready=True. A
// schedule-only config has no consumer, dispatch state, or trigger patterns.
func waitForOctobaConfigReady(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	timeout time.Duration,
) (apply.OctobaConfigStatus, error) {
	var status apply.OctobaConfigStatus
	var last error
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
			last = err
			return false, nil
		}
		last = nil
		status = current
		return octobaConfigReady(config, status), nil
	})
	if err != nil {
		if last != nil {
			return apply.OctobaConfigStatus{}, fmt.Errorf(
				"wait for OctobaConfig %q readiness in namespace %q: %w (last decode error: %v)",
				name,
				namespace,
				err,
				last,
			)
		}
		return apply.OctobaConfigStatus{}, fmt.Errorf(
			"wait for OctobaConfig %q readiness in namespace %q: %w (conditions: %+v)",
			name,
			namespace,
			err,
			status.Conditions,
		)
	}
	return status, nil
}

func octobaConfigReady(config *unstructured.Unstructured, status apply.OctobaConfigStatus) bool {
	generation := config.GetGeneration()
	if status.ObservedGeneration != generation {
		return false
	}
	for _, condition := range status.Conditions {
		if condition.Type == "Ready" {
			return condition.Status == "True" && condition.ObservedGeneration == generation
		}
	}
	return false
}

// dumpControllerLogs writes the controller pod logs so a failed wait shows why
// the controller did not finish reconciling.
func dumpControllerLogs(t *testing.T, ctx context.Context, namespace string) {
	t.Helper()

	pods, err := e2eCluster.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/component=controller",
	})
	if err != nil {
		t.Logf("list controller pods in namespace %q: %v", namespace, err)
		return
	}
	for _, pod := range pods.Items {
		logs, err := e2eCluster.client.CoreV1().Pods(namespace).
			GetLogs(pod.Name, &corev1.PodLogOptions{}).
			DoRaw(ctx)
		if err != nil {
			t.Logf("read logs of controller pod %q: %v", pod.Name, err)
			continue
		}
		t.Logf("controller pod %q logs:\n%s", pod.Name, logs)
	}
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
		annotations["octoba.io/replay"] = time.Now().UTC().Format(time.RFC3339Nano)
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
