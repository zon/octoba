//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/repository"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	repositoryApplyTimeout    = 2 * time.Minute
	repositoryApplyDeleteWait = 2 * time.Minute
	repositoryApplyRepo       = "github.com/zon/octoba-e2e"
	repositoryApplyConfig     = "config"
	repositoryApplyModel      = "anthropic/claude-sonnet-5-5"
	repositoryApplyProvider   = "anthropic"
	repositoryApplyPrompt     = "Review the order"
	repositoryApplyAPIKey     = "test-anthropic-key"
)

var (
	octobaConfigResource = schema.GroupVersionResource{
		Group:    "octoba.io",
		Version:  "v1alpha1",
		Resource: "octobaconfigs",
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
		attempts:        5,
		dispatchTimeout: "1h",
		workflowTTL:     "168h",
		image:           e2eReleaseImage.String(),
	}
	installOctoba(t, ctx, expectation, []string{workflowNamespace}, nil)

	root := t.TempDir()
	writeRepositoryApplyFixture(t, root, workflowNamespace, octobaNamespace)
	identity, err := repository.Resolve(root, repositoryApplyRepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}
	keyPath := filepath.Join(t.TempDir(), "anthropic.key")
	if err := os.WriteFile(keyPath, []byte(repositoryApplyAPIKey), 0o600); err != nil {
		t.Fatalf("write model API key: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", repositoryApplyRepo,
		"--model-api-key", repositoryApplyProvider+"="+keyPath,
	)...)

	openCodeSecretName := apply.RenderOpenCodeSecretName(identity.Identifier, repositoryApplyConfig)
	workflowNames := []string{"orders-created", "orders-prompted", "orders-reviewed"}

	assertRepositoryApplyConfig(
		t,
		ctx,
		workflowNamespace,
		octobaNamespace,
		identity,
		openCodeSecretName,
		[]string{"orders.created", "orders.prompted", "orders.reviewed"},
	)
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
		assertRepositoryApplyOpenCodeMount(t, template, openCodeSecretName)
	}

	assertRepositoryApplyWorkConfig(
		t,
		ctx,
		workflowNamespace,
		"orders-created",
		[]string{"run"},
		nil,
	)
	assertRepositoryApplyWorkConfig(
		t,
		ctx,
		workflowNamespace,
		"orders-prompted",
		[]string{"opencode", "run"},
		[]string{"--model", repositoryApplyModel, repositoryApplyPrompt},
	)
	assertRepositoryApplyOpenCodeSecret(
		t,
		ctx,
		workflowNamespace,
		openCodeSecretName,
		identity,
		repositoryApplyProvider,
		repositoryApplyAPIKey,
	)

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"delete",
		"--repo", repositoryApplyRepo,
	)...)

	assertRepositoryApplyDeleted(t, ctx, octobaNamespace, workflowNamespace, identity, openCodeSecretName)
	for _, name := range workflowNames {
		assertRepositoryApplyEventuallyNotFound(t, ctx, "WorkflowTemplate "+name, func() error {
			_, err := e2eCluster.dynamic.Resource(workflowTemplateResource).Namespace(workflowNamespace).Get(ctx, name, metav1.GetOptions{})
			return err
		})
	}
	if _, err := e2eCluster.client.CoreV1().Secrets(octobaNamespace).Get(ctx, "nats", metav1.GetOptions{}); err != nil {
		t.Errorf("source Secret was deleted: %v", err)
	}
	if _, err := e2eCluster.client.CoreV1().Secrets(workflowNamespace).Get(ctx, apply.NATSSecretName, metav1.GetOptions{}); err != nil {
		t.Errorf("chart NATS Secret copy was deleted: %v", err)
	}
	for _, name := range []string{chartControllerName, chartWorkflowBinding} {
		if _, err := e2eCluster.client.RbacV1().RoleBindings(workflowNamespace).Get(ctx, name, metav1.GetOptions{}); err != nil {
			t.Errorf("chart RoleBinding %q was deleted: %v", name, err)
		}
	}
}

func writeRepositoryApplyFixture(t *testing.T, root, workflowNamespace, octobaNamespace string) {
	t.Helper()

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
model: %s
triggers:
  orders.created:
    name: orders-created
    command: [run]
  orders.prompted:
    name: orders-prompted
    prompt: %q
  orders.reviewed:
    name: orders-reviewed
    command: [run]
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		repositoryApplyModel, repositoryApplyPrompt)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, repositoryApplyConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func assertRepositoryApplyConfig(
	t *testing.T,
	ctx context.Context,
	namespace, octobaNamespace string,
	identity repository.Identity,
	openCodeSecret string,
	subjects []string,
) {
	t.Helper()

	name := identity.Identifier
	config, err := e2eCluster.dynamic.Resource(octobaConfigResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OctobaConfig %q: %v", name, err)
	}
	assertRepositoryApplyIdentity(
		t,
		config.GetLabels(),
		config.GetAnnotations(),
		identity,
		repositoryApplyConfig,
		"OctobaConfig "+name,
	)
	if got, _, _ := unstructured.NestedString(config.Object, "spec", "octobaNamespace"); got != octobaNamespace {
		t.Errorf("OctobaConfig %q octobaNamespace = %q, want %q", name, got, octobaNamespace)
	}
	if got, _, _ := unstructured.NestedString(config.Object, "spec", "openCodeSecret"); got != openCodeSecret {
		t.Errorf("OctobaConfig %q openCodeSecret = %q, want %q", name, got, openCodeSecret)
	}
	assertRepositoryApplyWorkflowSubjects(t, config, subjects)
	assertRepositoryApplyReady(t, config)
}

func assertRepositoryApplyWorkflowSubjects(t *testing.T, config *unstructured.Unstructured, want []string) {
	t.Helper()

	triggers, found, err := unstructured.NestedSlice(config.Object, "spec", "triggers")
	if err != nil || !found {
		t.Fatalf("OctobaConfig %q has no triggers", config.GetName())
	}
	got := make([]string, 0, len(want))
	for _, raw := range triggers {
		trigger, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("OctobaConfig %q trigger is not an object", config.GetName())
		}
		entry, _ := trigger["subjects"].([]interface{})
		if len(entry) != 1 {
			t.Errorf("OctobaConfig %q trigger %v has subjects %v, want one", config.GetName(), trigger["name"], trigger["subjects"])
			continue
		}
		subject, _ := entry[0].(string)
		got = append(got, subject)
	}
	if !slices.Equal(got, want) {
		t.Errorf("OctobaConfig %q trigger subjects = %v, want %v", config.GetName(), got, want)
	}
}

func assertRepositoryApplyReady(t *testing.T, config *unstructured.Unstructured) {
	t.Helper()

	conditions, found, err := unstructured.NestedSlice(config.Object, "status", "conditions")
	if err != nil || !found {
		t.Errorf("OctobaConfig %q has no status conditions", config.GetName())
		return
	}
	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if !ok || condition["type"] != "Ready" {
			continue
		}
		if condition["status"] != "True" {
			t.Errorf("OctobaConfig %q Ready status = %v, want True", config.GetName(), condition["status"])
		}
		return
	}
	t.Errorf("OctobaConfig %q has no Ready condition", config.GetName())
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

func assertRepositoryApplyOpenCodeMount(
	t *testing.T,
	template *unstructured.Unstructured,
	secretName string,
) {
	t.Helper()

	templates, found, err := unstructured.NestedSlice(template.Object, "spec", "templates")
	if err != nil || !found || len(templates) == 0 {
		t.Errorf("WorkflowTemplate %q has no templates", template.GetName())
		return
	}
	step, ok := templates[0].(map[string]interface{})
	if !ok {
		t.Fatalf("WorkflowTemplate %q template is not an object", template.GetName())
	}

	volumes, _ := step["volumes"].([]interface{})
	foundVolume := false
	for _, raw := range volumes {
		volume, ok := raw.(map[string]interface{})
		if !ok || volume["name"] != "opencode" {
			continue
		}
		secret, ok := volume["secret"].(map[string]interface{})
		if !ok {
			t.Errorf("WorkflowTemplate %q opencode volume has no Secret", template.GetName())
			continue
		}
		if secret["secretName"] != secretName {
			t.Errorf(
				"WorkflowTemplate %q opencode volume Secret = %v, want %q",
				template.GetName(),
				secret["secretName"],
				secretName,
			)
		}
		foundVolume = true
	}
	if !foundVolume {
		t.Errorf("WorkflowTemplate %q has no opencode volume, want Secret %q", template.GetName(), secretName)
	}

	container, ok := step["container"].(map[string]interface{})
	if !ok {
		t.Fatalf("WorkflowTemplate %q has no container", template.GetName())
	}
	mounts, _ := container["volumeMounts"].([]interface{})
	foundMount := false
	for _, raw := range mounts {
		mount, ok := raw.(map[string]interface{})
		if !ok || mount["mountPath"] != "/etc/opencode/opencode.json" {
			continue
		}
		foundMount = true
		if mount["name"] != "opencode" {
			t.Errorf("WorkflowTemplate %q OpenCode mount name = %v, want opencode", template.GetName(), mount["name"])
		}
		if mount["subPath"] != apply.OpenCodeConfigKey {
			t.Errorf("WorkflowTemplate %q OpenCode mount subPath = %v, want %q", template.GetName(), mount["subPath"], apply.OpenCodeConfigKey)
		}
		if mount["readOnly"] != true {
			t.Errorf("WorkflowTemplate %q OpenCode mount is not read-only", template.GetName())
		}
	}
	if !foundMount {
		t.Errorf("WorkflowTemplate %q does not mount OpenCode credentials", template.GetName())
	}
}

func assertRepositoryApplyWorkConfig(
	t *testing.T,
	ctx context.Context,
	namespace, workflowName string,
	wantCommand, wantArgs []string,
) {
	t.Helper()

	name := workflowName + "-work"
	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get work ConfigMap %q: %v", name, err)
	}
	data, ok := configMap.Data[apply.WorkConfigMapKey]
	if !ok {
		t.Fatalf("work ConfigMap %q missing key %q", name, apply.WorkConfigMapKey)
	}
	var rendered apply.WorkConfig
	if err := yaml.Unmarshal([]byte(data), &rendered); err != nil {
		t.Fatalf("decode work ConfigMap %q: %v", name, err)
	}
	if !slices.Equal(rendered.Command, wantCommand) {
		t.Errorf("work ConfigMap %q command = %v, want %v", name, rendered.Command, wantCommand)
	}
	if !slices.Equal(rendered.Args, wantArgs) {
		t.Errorf("work ConfigMap %q args = %v, want %v", name, rendered.Args, wantArgs)
	}
}

func assertRepositoryApplyOpenCodeSecret(
	t *testing.T,
	ctx context.Context,
	namespace, name string,
	identity repository.Identity,
	provider, apiKey string,
) {
	t.Helper()

	secret, err := e2eCluster.client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OpenCode Secret %q: %v", name, err)
	}
	if secret.Type != corev1.SecretTypeOpaque {
		t.Errorf("OpenCode Secret %q type = %q, want %q", name, secret.Type, corev1.SecretTypeOpaque)
	}
	assertRepositoryApplyIdentity(
		t,
		secret.Labels,
		secret.Annotations,
		identity,
		repositoryApplyConfig,
		"Secret "+name,
	)
	if got := secret.Labels[apply.ComponentLabel]; got != apply.OpenCodeComponent {
		t.Errorf("OpenCode Secret %q component label = %q, want %q", name, got, apply.OpenCodeComponent)
	}

	data, ok := secret.Data[apply.OpenCodeConfigKey]
	if !ok {
		t.Fatalf("OpenCode Secret %q missing key %q", name, apply.OpenCodeConfigKey)
	}
	var rendered struct {
		Providers map[string]struct {
			Settings struct {
				APIKey string `json:"apiKey"`
			} `json:"settings"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &rendered); err != nil {
		t.Fatalf("decode OpenCode Secret %q: %v", name, err)
	}
	entry, ok := rendered.Providers[provider]
	if !ok {
		t.Fatalf("OpenCode Secret %q has no provider %q", name, provider)
	}
	if entry.Settings.APIKey != apiKey {
		t.Errorf("OpenCode Secret %q provider %q API key = %q, want %q", name, provider, entry.Settings.APIKey, apiKey)
	}
	if len(rendered.Providers) != 1 {
		t.Errorf("OpenCode Secret %q providers = %v, want only %q", name, rendered.Providers, provider)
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
	octobaNamespace, workflowNamespace string,
	identity repository.Identity,
	openCodeSecretName string,
) {
	t.Helper()

	assertRepositoryApplyEventuallyNotFound(t, ctx, "OctobaConfig "+identity.Identifier, func() error {
		_, err := e2eCluster.dynamic.Resource(octobaConfigResource).Namespace(workflowNamespace).Get(ctx, identity.Identifier, metav1.GetOptions{})
		return err
	})
	assertRepositoryApplyEventuallyNotFound(t, ctx, "ConfigMap orders-created-work", func() error {
		_, err := e2eCluster.client.CoreV1().ConfigMaps(workflowNamespace).Get(ctx, "orders-created-work", metav1.GetOptions{})
		return err
	})
	assertRepositoryApplyEventuallyNotFound(t, ctx, "Secret "+openCodeSecretName, func() error {
		_, err := e2eCluster.client.CoreV1().Secrets(workflowNamespace).Get(ctx, openCodeSecretName, metav1.GetOptions{})
		return err
	})
}

// Kubernetes garbage collects the generated resources after the OctobaConfig
// leaves the cluster, so absence can lag the delete command.
func assertRepositoryApplyEventuallyNotFound(t *testing.T, ctx context.Context, name string, get func() error) {
	t.Helper()

	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, repositoryApplyDeleteWait, true, func(context.Context) (bool, error) {
		err := get()
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		t.Errorf("%s still exists after delete: %v", name, err)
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

func withContext(args ...string) []string {
	if e2eCluster.context == "" {
		return args
	}
	return append([]string{"--context", e2eCluster.context}, args...)
}
