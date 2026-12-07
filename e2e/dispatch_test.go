//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

const (
	dispatchE2ERepo         = "github.com/zon/octoba-dispatch-e2e"
	dispatchE2EConfig       = "orders"
	dispatchE2EWorkflow     = "orders-created"
	dispatchE2ESourceSuffix = ".created"
	dispatchE2EOutputSuffix = ".processed"
	dispatchE2EInputBody    = `{"order":123}`
	dispatchE2EOutputBody   = `{"order":456,"source":"mounted-secret"}`

	dispatchE2EOutputSecret = "dispatch-output"
	dispatchE2EOutputKey    = "body"
	dispatchE2EOutputDir    = "/run/secrets/output"
	dispatchE2EOutputPath   = dispatchE2EOutputDir + "/" + dispatchE2EOutputKey
	dispatchE2EMarkerSecret = "dispatch-marker"
	dispatchE2EMarkerKey    = "marker"
	dispatchE2EMarkerPath   = "/run/secrets/marker"
	dispatchE2EMarker       = "dispatch-marker-value"

	dispatchWorkflowTimeout = 5 * time.Minute
	dispatchPollInterval    = 200 * time.Millisecond
)

func TestDispatchAndWorkOnKind(t *testing.T) {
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
	createDispatchE2ESecrets(t, ctx, workflowNamespace)

	root := t.TempDir()
	writeDispatchE2EFixture(t, root, workflowNamespace, octobaNamespace, stream)
	identity, err := repository.Resolve(root, dispatchE2ERepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", dispatchE2ERepo,
	)...)

	dispatcherName := apply.RenderDispatcherConfigMapName(identity.Identifier, dispatchE2EConfig)
	dispatcherConfigMap, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, dispatcherName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", dispatcherName, err)
	}
	state, err := apply.ReadDispatcherState(dispatcherConfigMap)
	if err != nil {
		t.Fatalf("read dispatcher ConfigMap %q: %v", dispatcherName, err)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	sourceSubject := stream + dispatchE2ESourceSuffix
	published, err := jetstream.PublishMsg(&nats.Msg{
		Subject: sourceSubject,
		Header:  nats.Header{"Content-Type": {"application/json"}},
		Data:    []byte(dispatchE2EInputBody),
	})
	if err != nil {
		t.Fatalf("publish source message: %v", err)
	}

	workflowName := dispatcher.WorkflowName(dispatchE2EWorkflow, stream, state.Epoch, published.Sequence)
	workflow, err := waitForWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, workflowName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for dispatcher Workflow: %v", err)
	}
	template, found, err := unstructured.NestedString(workflow.Object, "spec", "workflowTemplateRef", "name")
	if err != nil || !found || template != dispatchE2EWorkflow {
		t.Errorf("Workflow %q template = %q, want %q", workflow.GetName(), template, dispatchE2EWorkflow)
	}

	outputSubject := stream + dispatchE2EOutputSuffix
	stored, err := jetstream.GetLastMsg(stream, outputSubject)
	if err != nil {
		t.Fatalf("read output message on %q: %v", outputSubject, err)
	}
	if stored.Subject != outputSubject {
		t.Errorf("output subject = %q, want %q", stored.Subject, outputSubject)
	}
	if got := string(stored.Data); got != dispatchE2EOutputBody {
		t.Errorf("output data = %q, want %q", got, dispatchE2EOutputBody)
	}
}

func createDispatchE2ESecrets(t *testing.T, ctx context.Context, namespace string) {
	t.Helper()

	createSecret(t, ctx, namespace, dispatchE2EOutputSecret, map[string][]byte{
		dispatchE2EOutputKey: []byte(dispatchE2EOutputBody),
	})
	createSecret(t, ctx, namespace, dispatchE2EMarkerSecret, map[string][]byte{
		dispatchE2EMarkerKey: []byte(dispatchE2EMarker),
	})
}

func writeDispatchE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace, stream string) {
	t.Helper()

	command := fmt.Sprintf(
		`test "$(cat %s)" = %q || exit 1; cat %s > "$RESULT"`,
		dispatchE2EMarkerPath, dispatchE2EMarker, dispatchE2EOutputPath,
	)

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
secrets:
  - name: %s
    destDir: %s
workflows:
  %s:
    name: %s
    secrets:
      - name: %s
        destFile: %s
    command:
      - sh
      - -c
      - %q
    out:
      - subject: %s
        env: RESULT
        file: /outputs/processed.json
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		dispatchE2EOutputSecret, dispatchE2EOutputDir,
		stream+dispatchE2ESourceSuffix, dispatchE2EWorkflow,
		dispatchE2EMarkerSecret, dispatchE2EMarkerPath,
		command, stream+dispatchE2EOutputSuffix)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, dispatchE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func waitForWorkflow(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	timeout time.Duration,
) (*unstructured.Unstructured, error) {
	var workflow *unstructured.Unstructured
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		current, err := client.Resource(dispatcher.WorkflowResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		workflow = current
		switch workflowPhase(current) {
		case "Succeeded":
			return true, nil
		case "Failed", "Error":
			return false, fmt.Errorf("Workflow %q phase = %q%s%s",
				name, workflowPhase(current), workflowStatusDetail(current), workflowPodLogs(ctx, namespace, name))
		default:
			return false, nil
		}
	})
	if err != nil {
		return workflow, fmt.Errorf("wait for Workflow %q in namespace %q: %w", name, namespace, err)
	}
	return workflow, nil
}

func workflowPhase(workflow *unstructured.Unstructured) string {
	if workflow == nil {
		return ""
	}
	phase, found, err := unstructured.NestedString(workflow.Object, "status", "phase")
	if err != nil || !found {
		return ""
	}
	return phase
}

// workflowStatusDetail returns the status, condition, and node messages that
// explain a failed Workflow.
func workflowStatusDetail(workflow *unstructured.Unstructured) string {
	if workflow == nil {
		return ""
	}

	messages := []string{}
	seen := map[string]bool{}
	add := func(message string) {
		if message == "" || seen[message] {
			return
		}
		seen[message] = true
		messages = append(messages, message)
	}

	message, _, _ := unstructured.NestedString(workflow.Object, "status", "message")
	add(message)
	conditions, _, _ := unstructured.NestedSlice(workflow.Object, "status", "conditions")
	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		value, _ := condition["message"].(string)
		add(value)
	}
	nodes, _, _ := unstructured.NestedMap(workflow.Object, "status", "nodes")
	for _, raw := range nodes {
		node, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		value, _ := node["message"].(string)
		add(value)
	}
	if len(messages) == 0 {
		return ""
	}
	return ": " + strings.Join(messages, "; ")
}

// workflowPodLogs returns the logs of the Workflow's pods so a failed Workflow
// reports why its step failed.
func workflowPodLogs(ctx context.Context, namespace, name string) string {
	if e2eCluster.client == nil {
		return ""
	}

	pods, err := e2eCluster.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "workflows.argoproj.io/workflow=" + name,
	})
	if err != nil {
		return ""
	}

	tail := int64(200)
	var detail strings.Builder
	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			logs, err := e2eCluster.client.CoreV1().Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
				Container: container.Name,
				TailLines: &tail,
			}).DoRaw(ctx)
			if err != nil {
				continue
			}
			fmt.Fprintf(&detail, "\npod %s/%s container %s logs:\n%s", namespace, pod.Name, container.Name, logs)
		}
	}
	return detail.String()
}

func TestWorkflowPhase(t *testing.T) {
	tests := []struct {
		name     string
		workflow *unstructured.Unstructured
		want     string
	}{
		{
			name:     "succeeded",
			workflow: renderedWorkflow("orders", "orders-created", "Succeeded"),
			want:     "Succeeded",
		},
		{
			name:     "failed",
			workflow: renderedWorkflow("orders", "orders-created", "Failed"),
			want:     "Failed",
		},
		{
			name:     "missing phase",
			workflow: renderedWorkflow("orders", "orders-created", ""),
			want:     "",
		},
		{
			name: "missing status",
			workflow: &unstructured.Unstructured{Object: map[string]interface{}{
				"metadata": map[string]interface{}{"name": "orders-created"},
			}},
			want: "",
		},
		{
			name: "nil workflow",
			want: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := workflowPhase(test.workflow); got != test.want {
				t.Errorf("workflowPhase = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWaitForWorkflow(t *testing.T) {
	workflow := renderedWorkflow("orders", "orders-created", "Succeeded")
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{dispatcher.WorkflowResource: "WorkflowList"},
		workflow,
	)

	got, err := waitForWorkflow(context.Background(), client, "orders", "orders-created", time.Second)
	if err != nil {
		t.Fatalf("waitForWorkflow() error = %v", err)
	}
	if got.GetName() != "orders-created" {
		t.Errorf("waitForWorkflow() name = %q, want orders-created", got.GetName())
	}
}

func TestWaitForWorkflowFails(t *testing.T) {
	workflow := renderedWorkflow("orders", "orders-created", "Failed")
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{dispatcher.WorkflowResource: "WorkflowList"},
		workflow,
	)

	if _, err := waitForWorkflow(context.Background(), client, "orders", "orders-created", time.Second); err == nil {
		t.Fatal("waitForWorkflow() error = nil, want the failed phase")
	}
}

func renderedWorkflow(namespace, name, phase string) *unstructured.Unstructured {
	object := map[string]interface{}{
		"apiVersion": dispatcher.WorkflowAPIVersion,
		"kind":       dispatcher.WorkflowKind,
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": namespace,
		},
	}
	if phase != "" {
		object["status"] = map[string]interface{}{"phase": phase}
	}
	return &unstructured.Unstructured{Object: object}
}
