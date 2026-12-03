//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/repository"
	"go.yaml.in/yaml/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	repositoryApplyTimeout = 2 * time.Minute
	repositoryApplyRepo    = "github.com/zon/octoba-e2e"
	repositoryApplyConfig  = "orders"
)

var (
	customResourceDefinitionResource = schema.GroupVersionResource{
		Group:    "apiextensions.k8s.io",
		Version:  "v1",
		Resource: "customresourcedefinitions",
	}
	workflowTemplateResource = schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "workflowtemplates",
	}
)

func TestRepositoryApplyOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	ctx := context.Background()
	octobaNamespace := newTestNamespace(t, ctx)
	workflowNamespace := newTestNamespace(t, ctx)

	server := startNATS(t, natsAuth{token: "secret"})
	stream := addStream(t, server, "orders")
	createSecret(t, ctx, octobaNamespace, "nats", map[string][]byte{
		"token": []byte("secret"),
	})

	expectation := expectedBootstrap{
		namespace:       octobaNamespace,
		natsURL:         server.url,
		natsSecret:      "nats",
		auth:            "token",
		stream:          stream,
		payload:         serverPayload(t, server),
		attempts:        "5",
		dispatchTimeout: "1h",
		workflowTTL:     "168h",
		image:           e2eReleaseImage.String(),
	}
	runBootstrap(t, bootstrapArgs(expectation, server, e2eReleaseImage.repository, e2eReleaseImage.tag))
	ensureWorkflowTemplateCRD(t, ctx)

	root := t.TempDir()
	writeRepositoryApplyFixture(t, root, workflowNamespace, octobaNamespace)
	identity, err := repository.Resolve(root, repositoryApplyRepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", repositoryApplyRepo,
	)...)

	dispatcherName := apply.RenderDispatcherConfigMapName(identity.Identifier, repositoryApplyConfig)
	secretName := apply.RenderSecretCopyName(identity.Identifier, repositoryApplyConfig)
	roleBindingName := apply.RenderRoleBindingName(identity.Identifier, repositoryApplyConfig)
	workflowNames := []string{"orders-created", "orders-reviewed"}

	assertRepositoryApplyDispatcher(t, ctx, octobaNamespace, workflowNamespace, dispatcherName, identity)
	for _, name := range workflowNames {
		template := getWorkflowTemplate(t, ctx, workflowNamespace, name)
		assertRepositoryApplyIdentity(
			t,
			template.GetLabels(),
			template.GetAnnotations(),
			identity,
			repositoryApplyConfig,
			"WorkflowTemplate "+name,
		)
		assertRepositoryApplyWorkflowTemplate(t, template)
	}

	source, err := e2eCluster.client.CoreV1().Secrets(octobaNamespace).Get(ctx, "nats", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get source Secret: %v", err)
	}
	copied, err := e2eCluster.client.CoreV1().Secrets(workflowNamespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get copied Secret: %v", err)
	}
	assertRepositoryApplyIdentity(
		t,
		copied.Labels,
		copied.Annotations,
		identity,
		repositoryApplyConfig,
		"Secret "+copied.Name,
	)
	if !reflect.DeepEqual(copied.Data, source.Data) {
		t.Errorf("copied Secret data = %v, want %v", copied.Data, source.Data)
	}
	if _, err := e2eCluster.client.RbacV1().RoleBindings(workflowNamespace).Get(ctx, roleBindingName, metav1.GetOptions{}); err != nil {
		t.Fatalf("get RoleBinding %q: %v", roleBindingName, err)
	}
	if _, err := e2eCluster.client.CoreV1().ConfigMaps(workflowNamespace).Get(ctx, "orders-created-work", metav1.GetOptions{}); err != nil {
		t.Fatalf("get work ConfigMap: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"delete",
		"--repo", repositoryApplyRepo,
	)...)

	assertRepositoryApplyDeleted(t, ctx, octobaNamespace, workflowNamespace, dispatcherName, secretName, roleBindingName)
	for _, name := range workflowNames {
		_, err := e2eCluster.dynamic.Resource(workflowTemplateResource).Namespace(workflowNamespace).Get(ctx, name, metav1.GetOptions{})
		assertRepositoryApplyNotFound(t, "WorkflowTemplate", name, err)
	}
	if _, err := e2eCluster.client.CoreV1().Secrets(octobaNamespace).Get(ctx, "nats", metav1.GetOptions{}); err != nil {
		t.Errorf("source Secret was deleted: %v", err)
	}
}

func writeRepositoryApplyFixture(t *testing.T, root, workflowNamespace, octobaNamespace string) {
	t.Helper()

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
workflows:
  orders.created:
    name: orders-created
    command: [run]
  orders.reviewed:
    name: orders-reviewed
    command: [run]
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, repositoryApplyConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func assertRepositoryApplyDispatcher(
	t *testing.T,
	ctx context.Context,
	octobaNamespace, workflowNamespace, name string,
	identity repository.Identity,
) {
	t.Helper()

	dispatcher, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", name, err)
	}
	assertRepositoryApplyIdentity(
		t,
		dispatcher.Labels,
		dispatcher.Annotations,
		identity,
		repositoryApplyConfig,
		"ConfigMap "+dispatcher.Name,
	)

	data, ok := dispatcher.Data[apply.DispatcherConfigMapKey]
	if !ok {
		t.Fatalf("dispatcher ConfigMap missing key %q", apply.DispatcherConfigMapKey)
	}
	var rendered apply.DispatcherConfig
	if err := yaml.Unmarshal([]byte(data), &rendered); err != nil {
		t.Fatalf("decode dispatcher ConfigMap: %v", err)
	}
	if rendered.Epoch == "" {
		t.Error("dispatcher ConfigMap stream epoch is empty")
	}
	for name, pattern := range map[string]string{
		"orders-created":  "orders.created",
		"orders-reviewed": "orders.reviewed",
	} {
		workflow, ok := rendered.Workflows[name]
		if !ok {
			t.Errorf("dispatcher ConfigMap missing workflow %q", name)
			continue
		}
		if workflow.Namespace != workflowNamespace {
			t.Errorf("workflow %q namespace = %q, want %q", name, workflow.Namespace, workflowNamespace)
		}
		if sequence := workflow.Patterns[pattern]; sequence == 0 {
			t.Errorf("workflow %q pattern %q activation sequence = %d, want a positive sequence", name, pattern, sequence)
		}
	}
}

func assertRepositoryApplyWorkflowTemplate(t *testing.T, template *unstructured.Unstructured) {
	t.Helper()

	entrypoint, found, err := unstructured.NestedString(template.Object, "spec", "entrypoint")
	if err != nil || !found || entrypoint != "main" {
		t.Errorf("WorkflowTemplate %q entrypoint = %q, want main", template.GetName(), entrypoint)
	}
	templates, found, err := unstructured.NestedSlice(template.Object, "spec", "templates")
	if err != nil || !found || len(templates) == 0 {
		t.Errorf("WorkflowTemplate %q has no templates", template.GetName())
		return
	}
	step, ok := templates[0].(map[string]interface{})
	if !ok {
		t.Fatalf("WorkflowTemplate %q template is not an object", template.GetName())
	}
	if _, found := step["initContainers"]; found {
		t.Errorf("WorkflowTemplate %q has an init container, want none", template.GetName())
	}
	container, ok := step["container"].(map[string]interface{})
	if !ok {
		t.Fatalf("WorkflowTemplate %q has no container", template.GetName())
	}
	if image, _ := container["image"].(string); image != e2eWorkImage.String() {
		t.Errorf("WorkflowTemplate %q image = %q, want %q", template.GetName(), image, e2eWorkImage.String())
	}
	command, ok := container["command"].([]interface{})
	if !ok || len(command) != 2 || command[0] != "octoba" || command[1] != "work" {
		t.Errorf("WorkflowTemplate %q command = %v, want [octoba work]", template.GetName(), container["command"])
	}
}

func assertRepositoryApplyIdentity(
	t *testing.T,
	labels, annotations map[string]string,
	identity repository.Identity,
	configName, name string,
) {
	t.Helper()

	if got := labels[apply.ManagedByLabel]; got != "Octoba" {
		t.Errorf("%s managed-by label = %q, want Octoba", name, got)
	}
	if got := labels[apply.PartOfLabel]; got != identity.Identifier {
		t.Errorf("%s part-of label = %q, want %q", name, got, identity.Identifier)
	}
	if got := labels[apply.InstanceLabel]; got != configName {
		t.Errorf("%s instance label = %q, want %q", name, got, configName)
	}
	if got := annotations[apply.RepositoryAnnotation]; got != identity.Annotation {
		t.Errorf("%s repository annotation = %q, want %q", name, got, identity.Annotation)
	}
}

func assertRepositoryApplyDeleted(
	t *testing.T,
	ctx context.Context,
	octobaNamespace, workflowNamespace, dispatcherName, secretName, roleBindingName string,
) {
	t.Helper()

	_, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, dispatcherName, metav1.GetOptions{})
	assertRepositoryApplyNotFound(t, "ConfigMap", dispatcherName, err)

	_, err = e2eCluster.client.CoreV1().ConfigMaps(workflowNamespace).Get(ctx, "orders-created-work", metav1.GetOptions{})
	assertRepositoryApplyNotFound(t, "ConfigMap", "orders-created-work", err)

	_, err = e2eCluster.client.RbacV1().RoleBindings(workflowNamespace).Get(ctx, roleBindingName, metav1.GetOptions{})
	assertRepositoryApplyNotFound(t, "RoleBinding", roleBindingName, err)

	_, err = e2eCluster.client.CoreV1().Secrets(workflowNamespace).Get(ctx, secretName, metav1.GetOptions{})
	assertRepositoryApplyNotFound(t, "Secret", secretName, err)
}

func assertRepositoryApplyNotFound(t *testing.T, kind, name string, err error) {
	t.Helper()

	if err == nil {
		t.Errorf("%s %q still exists after delete", kind, name)
		return
	}
	if !apierrors.IsNotFound(err) {
		t.Errorf("get %s %q after delete: %v", kind, name, err)
	}
}

func getWorkflowTemplate(t *testing.T, ctx context.Context, namespace, name string) *unstructured.Unstructured {
	t.Helper()

	template, err := e2eCluster.dynamic.Resource(workflowTemplateResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get WorkflowTemplate %q: %v", name, err)
	}
	return template
}

func ensureWorkflowTemplateCRD(t *testing.T, ctx context.Context) {
	t.Helper()

	const name = "workflowtemplates.argoproj.io"
	_, err := e2eCluster.dynamic.Resource(customResourceDefinitionResource).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		root, rootErr := repositoryRoot()
		if rootErr != nil {
			t.Fatalf("find repository root: %v", rootErr)
		}
		path := filepath.Join(root, "internal", "apply", "testdata", "crds", name+".yaml")
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read WorkflowTemplate CRD fixture: %v", readErr)
		}
		var object map[string]interface{}
		if decodeErr := yaml.Unmarshal(data, &object); decodeErr != nil {
			t.Fatalf("decode WorkflowTemplate CRD fixture: %v", decodeErr)
		}
		if _, createErr := e2eCluster.dynamic.Resource(customResourceDefinitionResource).Create(
			ctx,
			&unstructured.Unstructured{Object: object},
			metav1.CreateOptions{},
		); createErr != nil {
			t.Fatalf("create WorkflowTemplate CRD: %v", createErr)
		}
		t.Cleanup(func() {
			_ = e2eCluster.dynamic.Resource(customResourceDefinitionResource).Delete(
				context.Background(),
				name,
				metav1.DeleteOptions{},
			)
		})
	} else if err != nil {
		t.Fatalf("get WorkflowTemplate CRD: %v", err)
	}

	err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		crd, err := e2eCluster.dynamic.Resource(customResourceDefinitionResource).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		return workflowTemplateCRDEstablished(crd), nil
	})
	if err != nil {
		t.Fatalf("wait for WorkflowTemplate CRD: %v", err)
	}
}

func workflowTemplateCRDEstablished(crd *unstructured.Unstructured) bool {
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

func withContext(args ...string) []string {
	if e2eCluster.context == "" {
		return args
	}
	return append([]string{"--context", e2eCluster.context}, args...)
}
