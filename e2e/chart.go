//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	"go.yaml.in/yaml/v4"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	chartReleaseName        = "octoba"
	chartWorkflowBinding    = "workflow"
	chartControllerName     = "controller"
	chartConfigsRoleName    = "controller-configs"
	chartConfigCRDName      = "octobaconfigs.octoba.io"
	chartInstallTimeout     = 5 * time.Minute
	chartDefaultAttempts    = 5
	chartDefaultTimeout     = "1h"
	chartDefaultWorkflowTTL = "168h"
	chartPathEnvironment    = "OCTOBA_E2E_CHART"
)

var configCRDResource = schema.GroupVersionResource{
	Group:    "apiextensions.k8s.io",
	Version:  "v1",
	Resource: "customresourcedefinitions",
}

type chartWebhookFilter struct {
	Path   string
	Values []string
}

type chartWebhookFilters struct {
	Require []chartWebhookFilter
	Reject  []chartWebhookFilter
}

type chartWebhookRepo struct {
	URI     string
	Secret  string
	Events  []string
	Filters chartWebhookFilters
}

type chartWebhooks struct {
	TLSSecret string
	Repos     []chartWebhookRepo
}

type chartOptions struct {
	namespace        string
	repoNamespaces   []string
	natsURL          string
	natsSecret       string
	natsAuth         string
	stream           string
	natsPayload      string
	dispatchAttempts int
	dispatchTimeout  string
	workflowTTL      string
	imageRepository  string
	imageTag         string
	webhooks         *chartWebhooks
}

func chartOptionsFrom(expectation expectedBootstrap, repoNamespaces []string, hooks *chartWebhooks) chartOptions {
	attempts := expectation.attempts
	if attempts == 0 {
		attempts = chartDefaultAttempts
	}
	dispatchTimeout := expectation.dispatchTimeout
	if dispatchTimeout == "" {
		dispatchTimeout = chartDefaultTimeout
	}
	workflowTTL := expectation.workflowTTL
	if workflowTTL == "" {
		workflowTTL = chartDefaultWorkflowTTL
	}

	return chartOptions{
		namespace:        expectation.namespace,
		repoNamespaces:   repoNamespaces,
		natsURL:          expectation.natsURL,
		natsSecret:       expectation.natsSecret,
		natsAuth:         expectation.auth,
		stream:           expectation.stream,
		natsPayload:      expectation.payload,
		dispatchAttempts: attempts,
		dispatchTimeout:  dispatchTimeout,
		workflowTTL:      workflowTTL,
		imageRepository:  e2eReleaseImage.repository,
		imageTag:         e2eReleaseImage.tag,
		webhooks:         hooks,
	}
}

func chartValues(options chartOptions) map[string]any {
	values := map[string]any{
		"repoNamespaces": stringValues(options.repoNamespaces),
		"nats": map[string]any{
			"url":    options.natsURL,
			"secret": options.natsSecret,
			"auth":   options.natsAuth,
			"tls":    false,
			"stream": options.stream,
		},
		"limits": map[string]any{
			"natsPayload":      options.natsPayload,
			"dispatchAttempts": options.dispatchAttempts,
			"dispatchTimeout":  options.dispatchTimeout,
			"workflowTTL":      options.workflowTTL,
		},
		"image": map[string]any{
			"repository": options.imageRepository,
			"tag":        options.imageTag,
		},
		"certManager": map[string]any{
			"enabled": false,
		},
	}

	if options.webhooks != nil {
		values["webhooks"] = map[string]any{
			"enabled": true,
			"tls": map[string]any{
				"secret": options.webhooks.TLSSecret,
			},
			"repos": webhookValues(options.webhooks.Repos),
		}
	}
	return values
}

func webhookValues(repos []chartWebhookRepo) []any {
	values := make([]any, 0, len(repos))
	for _, repo := range repos {
		value := map[string]any{
			"uri":    repo.URI,
			"secret": repo.Secret,
		}
		if len(repo.Events) > 0 {
			value["events"] = stringValues(repo.Events)
		}
		if filters := filterValues(repo.Filters); len(filters) > 0 {
			value["filters"] = filters
		}
		values = append(values, value)
	}
	return values
}

func filterValues(filters chartWebhookFilters) map[string]any {
	values := map[string]any{}
	if len(filters.Require) > 0 {
		values["require"] = filterEntries(filters.Require)
	}
	if len(filters.Reject) > 0 {
		values["reject"] = filterEntries(filters.Reject)
	}
	return values
}

func filterEntries(entries []chartWebhookFilter) []any {
	values := make([]any, 0, len(entries))
	for _, entry := range entries {
		values = append(values, map[string]any{
			"path":   entry.Path,
			"values": stringValues(entry.Values),
		})
	}
	return values
}

func stringValues(values []string) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func installOctoba(
	t *testing.T,
	ctx context.Context,
	expectation expectedBootstrap,
	repoNamespaces []string,
	hooks *chartWebhooks,
) {
	t.Helper()

	options := chartOptionsFrom(expectation, repoNamespaces, hooks)
	installChart(t, ctx, options)
	assertControllerResources(t, ctx, expectation)
	assertChartRepoResources(t, ctx, options)
}

func installChart(t *testing.T, ctx context.Context, options chartOptions) {
	t.Helper()

	if _, err := exec.LookPath("helm"); err != nil {
		t.Fatalf("helm is required to install the chart: %v", err)
	}
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("find repository root: %v", err)
	}

	values, err := yaml.Marshal(chartValues(options))
	if err != nil {
		t.Fatalf("encode chart values: %v", err)
	}
	valuesPath := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(valuesPath, values, 0o600); err != nil {
		t.Fatalf("write chart values: %v", err)
	}

	args := []string{
		"upgrade", "--install", chartReleaseName, resolveChartPath(root),
		"--namespace", options.namespace,
		"--values", valuesPath,
		"--timeout", chartInstallTimeout.String(),
	}
	args = append(args, helmClusterArgs()...)
	adoptConfigCRD(t, options.namespace)
	if output, err := run("helm", args...); err != nil {
		t.Fatalf("install chart in namespace %q: %v\n%s", options.namespace, err, output)
	}
	t.Cleanup(func() {
		uninstallChart(t, options.namespace)
	})

	waitForDeployment(t, ctx, options.namespace, chartControllerName)
	if options.webhooks != nil {
		waitForDeployment(t, ctx, options.namespace, webhooks.DeploymentName)
	}
}

func resolveChartPath(root string) string {
	if path := strings.TrimSpace(os.Getenv(chartPathEnvironment)); path != "" {
		return path
	}
	return filepath.Join(root, "chart")
}

func helmClusterArgs() []string {
	var args []string
	if e2eCluster.kubeconfig != "" {
		args = append(args, "--kubeconfig", e2eCluster.kubeconfig)
	}
	if e2eCluster.context != "" {
		args = append(args, "--kube-context", e2eCluster.context)
	}
	return args
}

func uninstallChart(t *testing.T, namespace string) {
	t.Helper()

	args := []string{"uninstall", chartReleaseName, "--namespace", namespace, "--ignore-not-found"}
	args = append(args, helmClusterArgs()...)
	if output, err := run("helm", args...); err != nil {
		t.Logf("uninstall chart from namespace %q: %v\n%s", namespace, err, output)
	}
}

// The chart keeps the cluster-scoped CRD on uninstall, so Helm rejects the next
// release in another namespace until the CRD names that release as its owner.
func adoptConfigCRD(t *testing.T, namespace string) {
	t.Helper()

	ctx := context.Background()
	patch := fmt.Sprintf(
		`{"metadata":{"annotations":{"meta.helm.sh/release-name":%q,"meta.helm.sh/release-namespace":%q}}}`,
		chartReleaseName,
		namespace,
	)
	_, err := e2eCluster.dynamic.Resource(configCRDResource).Patch(
		ctx,
		chartConfigCRDName,
		types.MergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatalf("adopt CRD %q: %v", chartConfigCRDName, err)
	}
}

func waitForDeployment(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, chartInstallTimeout, true, func(ctx context.Context) (bool, error) {
		deployment, err := e2eCluster.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return deploymentReady(deployment), nil
	})
	if err != nil {
		t.Fatalf("wait for Deployment %q in namespace %q: %v", name, namespace, err)
	}
}

func assertChartRepoResources(t *testing.T, ctx context.Context, options chartOptions) {
	t.Helper()

	if len(options.repoNamespaces) == 0 {
		return
	}
	source, err := e2eCluster.client.CoreV1().Secrets(options.namespace).Get(ctx, options.natsSecret, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get source Secret %q: %v", options.natsSecret, err)
	}

	seen := make(map[string]struct{}, len(options.repoNamespaces))
	for _, namespace := range options.repoNamespaces {
		if _, ok := seen[namespace]; ok {
			continue
		}
		seen[namespace] = struct{}{}

		controller := getRoleBinding(t, ctx, namespace, chartControllerName)
		assertLabels(t, controller.Labels)
		if controller.RoleRef.Kind != "ClusterRole" || controller.RoleRef.Name != chartControllerName {
			t.Errorf("%s controller RoleRef = %+v, want ClusterRole %q", namespace, controller.RoleRef, chartControllerName)
		}
		assertRoleBindingSubject(t, controller, chartControllerName, options.namespace)

		workflow := getRoleBinding(t, ctx, namespace, chartWorkflowBinding)
		assertLabels(t, workflow.Labels)
		if workflow.RoleRef.Kind != "ClusterRole" || workflow.RoleRef.Name != bootstrap.WorkflowClusterRoleName {
			t.Errorf("%s workflow RoleRef = %+v, want ClusterRole %q", namespace, workflow.RoleRef, bootstrap.WorkflowClusterRoleName)
		}
		assertRoleBindingSubject(t, workflow, "default", namespace)

		secret, err := e2eCluster.client.CoreV1().Secrets(namespace).Get(ctx, apply.NATSSecretName, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get NATS Secret copy in namespace %q: %v", namespace, err)
		}
		assertLabels(t, secret.Labels)
		if keys := differingSecretKeys(secret.Data, source.Data); len(keys) > 0 {
			t.Errorf("%s %s data keys differ: %v", namespace, apply.NATSSecretName, keys)
		}
	}
}

func differingSecretKeys(got, want map[string][]byte) []string {
	var keys []string
	for key, gotValue := range got {
		wantValue, ok := want[key]
		if !ok || !bytes.Equal(gotValue, wantValue) {
			keys = append(keys, key)
		}
	}
	for key := range want {
		if _, ok := got[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func getRoleBinding(t *testing.T, ctx context.Context, namespace, name string) *rbacv1.RoleBinding {
	t.Helper()

	binding, err := e2eCluster.client.RbacV1().RoleBindings(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get RoleBinding %q in namespace %q: %v", name, namespace, err)
	}
	return binding
}

func assertRoleBindingSubject(t *testing.T, binding *rbacv1.RoleBinding, name, namespace string) {
	t.Helper()

	if len(binding.Subjects) != 1 {
		t.Fatalf("RoleBinding %q subjects = %+v, want one", binding.Name, binding.Subjects)
	}
	subject := binding.Subjects[0]
	if subject.Kind != rbacv1.ServiceAccountKind || subject.Name != name || subject.Namespace != namespace {
		t.Errorf("RoleBinding %q subject = %+v, want %s/%s", binding.Name, subject, namespace, name)
	}
}
