//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/webhooks"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	webhookGatewayE2EConfig     = "webhook-gateway"
	webhookGatewayE2EName       = "webhook-gateway-push"
	webhookGatewayE2ESubject    = "github.zon/octoba-e2e.push"
	webhookGatewayE2EOutput     = "github.zon/octoba-e2e.processed"
	webhookGatewayE2EOutputBody = `{"webhook":"processed"}`
	webhookGatewayE2ESecret     = "hook-secret"
	webhookGatewayE2EDelivery   = "delivery-gateway-e2e"
)

func TestWebhookGatewayOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	ctx := context.Background()
	octobaNamespace := newTestNamespace(t, ctx)
	workflowNamespace := newTestNamespace(t, ctx)

	server := startNATS(t, natsAuth{token: "secret"})
	stream := addStream(t, server, "webhooks")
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

	createWebhooksTLSSecret(t, ctx, octobaNamespace, webhooksE2ETLSSecret)
	createSecret(t, ctx, octobaNamespace, webhooksE2ERepoSecret, map[string][]byte{
		"secret": []byte(webhookGatewayE2ESecret),
	})

	root := t.TempDir()
	writeWebhookGatewayE2EFixture(t, root, workflowNamespace, octobaNamespace)
	identity, err := repository.Resolve(root, webhooksE2ERepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", webhooksE2ERepo,
	)...)

	configPath := filepath.Join(t.TempDir(), "webhooks.yaml")
	if err := os.WriteFile(configPath, []byte(webhooksConfigData()), 0o600); err != nil {
		t.Fatalf("write webhooks config: %v", err)
	}
	args := []string{
		"webhooks", configPath,
		"--namespace", octobaNamespace,
		"--image-repository", e2eReleaseImage.repository,
		"--image-tag", e2eReleaseImage.tag,
	}
	if e2eCluster.context != "" {
		args = append(args, "--context", e2eCluster.context)
	}
	runOctoba(t, "", webhooksE2ETimeout, args...)

	waitForWebhookGateway(t, ctx, octobaNamespace)
	url := startServicePortForward(t, ctx, octobaNamespace, webhooks.ServiceName, webhooks.ServicePort)

	body := []byte(`{"repository":{"html_url":"https://github.com/zon/octoba-e2e"},"ref":"refs/heads/main"}`)
	headers := map[string]string{
		"X-GitHub-Event":                         "push",
		"X-GitHub-Delivery":                      webhookGatewayE2EDelivery,
		"X-GitHub-Hook-ID":                       "hook-1",
		"X-GitHub-Hook-Installation-Target-ID":   "target-1",
		"X-GitHub-Hook-Installation-Target-Type": "Repository",
		"Content-Type":                           "application/json",
		"User-Agent":                             "GitHub-Hookshot/e2e",
	}
	if status := postSignedWebhook(t, url, webhookGatewayE2ESecret, body, headers); status != http.StatusAccepted {
		t.Fatalf("webhook status = %d, want %d", status, http.StatusAccepted)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	stored := getWebhookWorkMessage(t, jetstream, stream, webhookGatewayE2ESubject)
	if stored.Subject != webhookGatewayE2ESubject {
		t.Errorf("stored subject = %q, want %q", stored.Subject, webhookGatewayE2ESubject)
	}
	if !bytes.Equal(stored.Data, body) {
		t.Errorf("stored body = %q, want %q", stored.Data, body)
	}

	dispatcherName := apply.RenderDispatcherConfigMapName(identity.Identifier, webhookGatewayE2EConfig)
	dispatcherConfigMap, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, dispatcherName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", dispatcherName, err)
	}
	state, err := apply.ReadDispatcherState(dispatcherConfigMap)
	if err != nil {
		t.Fatalf("read dispatcher ConfigMap %q: %v", dispatcherName, err)
	}

	workflowName := dispatcher.WorkflowName(webhookGatewayE2EName, stream, state.Epoch, stored.Sequence)
	workflow, err := waitForWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, workflowName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for webhook Workflow: %v", err)
	}
	template, found, err := unstructured.NestedString(workflow.Object, "spec", "workflowTemplateRef", "name")
	if err != nil || !found || template != webhookGatewayE2EName {
		t.Errorf("Workflow %q template = %q, want %q", workflow.GetName(), template, webhookGatewayE2EName)
	}

	output, err := jetstream.GetLastMsg(stream, webhookGatewayE2EOutput)
	if err != nil {
		t.Fatalf("read output message on %q: %v", webhookGatewayE2EOutput, err)
	}
	if output.Subject != webhookGatewayE2EOutput {
		t.Errorf("output subject = %q, want %q", output.Subject, webhookGatewayE2EOutput)
	}
	if got := string(output.Data); got != webhookGatewayE2EOutputBody {
		t.Errorf("output data = %q, want %q", got, webhookGatewayE2EOutputBody)
	}
}

func writeWebhookGatewayE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace string) {
	t.Helper()

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
workflows:
  %s:
    name: %s
    command:
      - sh
      - -c
      - |
        printf '%%s' '%s' > "$RESULT"
    out:
      - subject: %s
        env: RESULT
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		webhookGatewayE2ESubject, webhookGatewayE2EName, webhookGatewayE2EOutputBody, webhookGatewayE2EOutput)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, webhookGatewayE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func waitForWebhookGateway(t *testing.T, ctx context.Context, namespace string) {
	t.Helper()

	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, webhooksE2ETimeout, true, func(ctx context.Context) (bool, error) {
		deployment, err := e2eCluster.client.AppsV1().Deployments(namespace).Get(ctx, webhooks.DeploymentName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return deploymentReady(deployment), nil
	})
	if err != nil {
		t.Fatalf("wait for webhook gateway Deployment: %v", err)
	}
}
