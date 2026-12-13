//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	argoVersion              = "v4.1.7"
	argoNamespace            = "argo"
	argoControllerDeployment = "workflow-controller"
	argoInstallManifestURL   = "https://github.com/argoproj/argo-workflows/releases/download/%s/install.yaml"
	argoInstallTimeout       = 10 * time.Minute
	argoReadyTimeout         = 5 * time.Minute
	argoPollInterval         = 200 * time.Millisecond
	cronWorkflowCRDName      = "cronworkflows.argoproj.io"
)

var customResourceDefinitionResource = schema.GroupVersionResource{
	Group:    "apiextensions.k8s.io",
	Version:  "v1",
	Resource: "customresourcedefinitions",
}

func argoManifestURL(version string) string {
	return fmt.Sprintf(argoInstallManifestURL, version)
}

func ensureArgo(c cluster) error {
	if err := ensureNamespace(c, argoNamespace); err != nil {
		return fmt.Errorf("create Argo namespace: %w", err)
	}
	if err := installArgo(c); err != nil {
		return err
	}
	if err := waitForArgo(c); err != nil {
		return err
	}
	return nil
}

func installArgo(c cluster) error {
	output, err := runCluster(c, "kubectl", argoInstallArgs(c)...)
	if err != nil {
		return fmt.Errorf("apply Argo Workflows %s: %v\n%s", argoVersion, err, output)
	}
	return nil
}

func argoInstallArgs(c cluster) []string {
	args := []string{
		"apply",
		"--namespace", argoNamespace,
		"--server-side",
		"--force-conflicts",
		"--filename", argoManifestURL(argoVersion),
	}
	if c.context == "" {
		return args
	}
	return append([]string{"--context", c.context}, args...)
}

func waitForArgo(c cluster) error {
	ctx, cancel := context.WithTimeout(context.Background(), argoReadyTimeout)
	defer cancel()

	if err := waitForWorkflowTemplateCRD(ctx, c.dynamic); err != nil {
		return fmt.Errorf("wait for WorkflowTemplate CRD: %w", err)
	}
	if err := waitForCronWorkflowCRD(ctx, c.dynamic); err != nil {
		return fmt.Errorf("wait for CronWorkflow CRD: %w", err)
	}
	if err := waitForArgoController(ctx, c.client); err != nil {
		return fmt.Errorf("wait for Argo workflow controller: %w", err)
	}
	return nil
}

func waitForWorkflowTemplateCRD(ctx context.Context, client dynamic.Interface) error {
	return waitForCRD(ctx, client, "workflowtemplates.argoproj.io")
}

func waitForCronWorkflowCRD(ctx context.Context, client dynamic.Interface) error {
	return waitForCRD(ctx, client, cronWorkflowCRDName)
}

func waitForCRD(ctx context.Context, client dynamic.Interface, name string) error {
	return wait.PollUntilContextTimeout(ctx, argoPollInterval, argoReadyTimeout, true, func(ctx context.Context) (bool, error) {
		crd, err := client.Resource(customResourceDefinitionResource).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return crdEstablished(crd), nil
	})
}

func waitForArgoController(ctx context.Context, client kubernetes.Interface) error {
	return wait.PollUntilContextTimeout(ctx, argoPollInterval, argoReadyTimeout, true, func(ctx context.Context) (bool, error) {
		deployment, err := client.AppsV1().Deployments(argoNamespace).Get(ctx, argoControllerDeployment, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return deploymentReady(deployment), nil
	})
}

func crdEstablished(crd *unstructured.Unstructured) bool {
	conditions, found, err := unstructured.NestedSlice(crd.Object, "status", "conditions")
	if err != nil || !found {
		return false
	}
	for _, condition := range conditions {
		values, ok := condition.(map[string]interface{})
		if !ok {
			continue
		}
		if values["type"] == "Established" && values["status"] == "True" {
			return true
		}
	}
	return false
}

func deploymentReady(deployment *appsv1.Deployment) bool {
	if deployment.Generation != deployment.Status.ObservedGeneration {
		return false
	}
	if deployment.Status.AvailableReplicas == 0 {
		return false
	}
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentAvailable && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

func ensureNamespace(c cluster, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), argoInstallTimeout)
	defer cancel()

	_, err := c.client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	_, err = c.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func runCluster(c cluster, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), argoInstallTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	command.Env = clusterEnvironment(c)
	return command.CombinedOutput()
}

func clusterEnvironment(c cluster) []string {
	if c.kubeconfig == "" {
		return os.Environ()
	}
	environment := make([]string, 0, len(os.Environ())+1)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "KUBECONFIG=") {
			environment = append(environment, value)
		}
	}
	return append(environment, "KUBECONFIG="+c.kubeconfig)
}
