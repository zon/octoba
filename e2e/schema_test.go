//go:build e2e

package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/repository"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	schemaE2ERepo   = "github.com/zon/octoba-schema-e2e"
	schemaE2EConfig = "config"

	schemaE2EValidName                 = "orders-valid"
	schemaE2EValidSourceSuffix         = ".valid"
	schemaE2EValidOutputSuffix         = ".valid-output"
	schemaE2EValidInputBody            = `{"id":"A-1"}`
	schemaE2EValidOutputBody           = `{"id":"A-1","status":"processed"}`
	schemaE2EBadInputName              = "orders-bad-input"
	schemaE2EBadInputSourceSuffix      = ".bad-input"
	schemaE2EBadInputDeadLetterSuffix  = ".bad-input-dead"
	schemaE2EBadInputBody              = `{"id":123}`
	schemaE2EBadOutputName             = "orders-bad-output"
	schemaE2EBadOutputSourceSuffix     = ".bad-output"
	schemaE2EBadOutputResultSuffix     = ".bad-output-result"
	schemaE2EBadOutputInputBody        = `{"id":"B-1"}`
	schemaE2EBadOutputBody             = `{"id":"B-1","status":"bad"}`
	schemaE2EBadOutputFile             = "/outputs/bad-output.json"
	schemaE2EInputDeadLetterBodyHeader = "Octoba-Body-Missing"
)

func TestSchemaOnKind(t *testing.T) {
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
	writeSchemaE2EFixture(t, root, workflowNamespace, octobaNamespace, stream)
	identity, err := repository.Resolve(root, schemaE2ERepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", schemaE2ERepo,
	)...)

	status, err := waitForOctobaConfigStatus(
		ctx,
		e2eCluster.dynamic,
		workflowNamespace,
		identity.Identifier,
		dispatchWorkflowTimeout,
	)
	if err != nil {
		dumpControllerLogs(t, ctx, octobaNamespace)
		t.Fatalf("wait for OctobaConfig status: %v", err)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	validSequence := publishSchemaE2EMessage(
		t,
		jetstream,
		stream+schemaE2EValidSourceSuffix,
		schemaE2EValidInputBody,
	)
	validWorkflow := waitForSchemaWorkflow(
		t,
		ctx,
		workflowNamespace,
		dispatcher.WorkflowName(schemaE2EValidName, stream, status.Epoch, validSequence),
	)
	assertSchemaWorkflowPhase(t, validWorkflow, "Succeeded")
	assertSchemaWorkflowExitCode(t, validWorkflow, "0")
	assertSchemaOutput(t, jetstream, stream, stream+schemaE2EValidOutputSuffix, schemaE2EValidOutputBody)

	badInputSequence := publishSchemaE2EMessage(
		t,
		jetstream,
		stream+schemaE2EBadInputSourceSuffix,
		schemaE2EBadInputBody,
	)
	badInputWorkflow := waitForSchemaWorkflow(
		t,
		ctx,
		workflowNamespace,
		dispatcher.WorkflowName(schemaE2EBadInputName, stream, status.Epoch, badInputSequence),
	)
	assertSchemaWorkflowPhase(t, badInputWorkflow, "Failed")
	assertSchemaWorkflowExitCode(t, badInputWorkflow, "3")
	assertSchemaHeaderOnlyDeadLetter(
		t,
		jetstream,
		stream,
		stream+schemaE2EBadInputDeadLetterSuffix,
		stream+schemaE2EBadInputSourceSuffix,
	)

	badOutputSequence := publishSchemaE2EMessage(
		t,
		jetstream,
		stream+schemaE2EBadOutputSourceSuffix,
		schemaE2EBadOutputInputBody,
	)
	badOutputWorkflow := waitForSchemaWorkflow(
		t,
		ctx,
		workflowNamespace,
		dispatcher.WorkflowName(schemaE2EBadOutputName, stream, status.Epoch, badOutputSequence),
	)
	assertSchemaWorkflowPhase(t, badOutputWorkflow, "Failed")
	assertSchemaWorkflowExitCode(t, badOutputWorkflow, "1")
	assertNoSchemaOutput(t, jetstream, stream, stream+schemaE2EBadOutputResultSuffix)
}

func writeSchemaE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace, stream string) {
	t.Helper()

	validSubject := stream + schemaE2EValidOutputSuffix
	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
schemas:
  order:
    type: object
    required: [id]
    properties:
      id:
        type: string
  processed:
    type: object
    required: [id, status]
    properties:
      id:
        type: string
      status:
        const: processed
triggers:
  %s:
    name: %s
    input:
      schema: order
    command:
      - sh
      - -c
      - |
        printf '%%s' '%s' > /tmp/valid.json
        octoba validate %s /tmp/valid.json
        octoba output %s /tmp/valid.json
    out:
      - subject: %s
        schema: processed
  %s:
    name: %s
    input:
      schema: order
    deadLetter: %s
    command: [sh, -c, "exit 0"]
  %s:
    name: %s
    input:
      schema: order
    command:
      - sh
      - -c
      - |
        printf '%%s' '%s' > %s
    out:
      - subject: %s
        file: %s
        schema: processed
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		stream+schemaE2EValidSourceSuffix, schemaE2EValidName,
		schemaE2EValidOutputBody, validSubject, validSubject, validSubject,
		stream+schemaE2EBadInputSourceSuffix, schemaE2EBadInputName,
		stream+schemaE2EBadInputDeadLetterSuffix,
		stream+schemaE2EBadOutputSourceSuffix, schemaE2EBadOutputName,
		schemaE2EBadOutputBody, schemaE2EBadOutputFile,
		stream+schemaE2EBadOutputResultSuffix, schemaE2EBadOutputFile)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, schemaE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func publishSchemaE2EMessage(
	t *testing.T,
	jetstream nats.JetStreamContext,
	subject, body string,
) uint64 {
	t.Helper()

	published, err := jetstream.PublishMsg(&nats.Msg{
		Subject: subject,
		Header:  nats.Header{"Content-Type": {"application/json"}},
		Data:    []byte(body),
	})
	if err != nil {
		t.Fatalf("publish source message on %q: %v", subject, err)
	}
	return published.Sequence
}

func waitForSchemaWorkflow(
	t *testing.T,
	ctx context.Context,
	namespace, name string,
) *unstructured.Unstructured {
	t.Helper()

	var workflow *unstructured.Unstructured
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, dispatchWorkflowTimeout, true, func(ctx context.Context) (bool, error) {
		current, err := e2eCluster.dynamic.Resource(dispatcher.WorkflowResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		workflow = current
		switch workflowPhase(current) {
		case "Succeeded", "Failed", "Error":
			return true, nil
		default:
			return false, nil
		}
	})
	if err != nil {
		t.Fatalf("wait for Workflow %q in namespace %q: %v", name, namespace, err)
	}
	return workflow
}

func assertSchemaWorkflowPhase(t *testing.T, workflow *unstructured.Unstructured, want string) {
	t.Helper()

	if got := workflowPhase(workflow); got != want {
		t.Errorf(
			"Workflow %q phase = %q, want %q%s",
			workflow.GetName(),
			got,
			want,
			workflowStatusDetail(workflow),
		)
	}
}

func assertSchemaWorkflowExitCode(t *testing.T, workflow *unstructured.Unstructured, want string) {
	t.Helper()

	codes := schemaWorkflowExitCodes(workflow)
	if slices.Contains(codes, want) {
		return
	}
	t.Errorf(
		"Workflow %q exit codes = %v, want %q%s",
		workflow.GetName(),
		codes,
		want,
		workflowStatusDetail(workflow),
	)
}

func schemaWorkflowExitCodes(workflow *unstructured.Unstructured) []string {
	nodes, _, err := unstructured.NestedMap(workflow.Object, "status", "nodes")
	if err != nil {
		return nil
	}

	codes := make([]string, 0, len(nodes))
	for _, raw := range nodes {
		node, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		code, _, err := unstructured.NestedString(node, "outputs", "exitCode")
		if err != nil || code == "" {
			continue
		}
		codes = append(codes, code)
	}
	return codes
}

func assertSchemaOutput(
	t *testing.T,
	jetstream nats.JetStreamContext,
	stream, subject, want string,
) {
	t.Helper()

	stored, err := jetstream.GetLastMsg(stream, subject)
	if err != nil {
		t.Fatalf("read output message on %q: %v", subject, err)
	}
	if stored.Subject != subject {
		t.Errorf("output subject = %q, want %q", stored.Subject, subject)
	}
	if got := string(stored.Data); got != want {
		t.Errorf("output data = %q, want %q", got, want)
	}
}

func assertNoSchemaOutput(t *testing.T, jetstream nats.JetStreamContext, stream, subject string) {
	t.Helper()

	_, err := jetstream.GetLastMsg(stream, subject)
	if !errors.Is(err, nats.ErrMsgNotFound) {
		t.Errorf("read output message on %q: error = %v, want no message", subject, err)
	}
}

func assertSchemaHeaderOnlyDeadLetter(
	t *testing.T,
	jetstream nats.JetStreamContext,
	stream, subject, sourceSubject string,
) {
	t.Helper()

	deadLetter, err := jetstream.GetLastMsg(stream, subject)
	if err != nil {
		t.Fatalf("read dead letter on %q: %v", subject, err)
	}
	if len(deadLetter.Data) != 0 {
		t.Errorf("dead letter body = %q, want header-only", deadLetter.Data)
	}
	if got := deadLetter.Header.Get(schemaE2EInputDeadLetterBodyHeader); got != "true" {
		t.Errorf("%s = %q, want true", schemaE2EInputDeadLetterBodyHeader, got)
	}
	if got := deadLetter.Header.Get("Octoba-Phase"); got != "input" {
		t.Errorf("Octoba-Phase = %q, want input", got)
	}
	if got := deadLetter.Header.Get("Octoba-Subject"); got != sourceSubject {
		t.Errorf("Octoba-Subject = %q, want %q", got, sourceSubject)
	}
}
