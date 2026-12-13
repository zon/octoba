//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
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
	"github.com/zon/octoba/internal/work"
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
	scheduleE2ERepo             = "github.com/zon/octoba-schedule-e2e"
	scheduleE2EConfig           = "config"
	scheduleE2EOutputName       = "schedule-output"
	scheduleE2EDeadLetterName   = "schedule-dead-letter"
	scheduleE2EOutputCron       = "* * * * *"
	scheduleE2EDeadLetterCron   = "*/1 * * * *"
	scheduleE2EOutputBody       = `{"schedule":"output"}`
	scheduleE2EOutputSuffix     = ".processed"
	scheduleE2EDeadLetterSuffix = ".failed"
)

var cronWorkflowResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "cronworkflows",
}

func TestScheduleOnKind(t *testing.T) {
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
	writeScheduleE2EFixture(t, root, workflowNamespace, octobaNamespace, stream)
	identity, err := repository.Resolve(root, scheduleE2ERepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", scheduleE2ERepo,
	)...)

	if _, err := waitForOctobaConfigReady(
		ctx,
		e2eCluster.dynamic,
		workflowNamespace,
		identity.Identifier,
		dispatchWorkflowTimeout,
	); err != nil {
		dumpControllerLogs(t, ctx, octobaNamespace)
		t.Fatalf("wait for OctobaConfig readiness: %v", err)
	}

	cronWorkflowNames := []string{scheduleE2EOutputName, scheduleE2EDeadLetterName}
	for _, name := range cronWorkflowNames {
		if _, err := waitForCronWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, name, dispatchWorkflowTimeout); err != nil {
			dumpControllerLogs(t, ctx, octobaNamespace)
			t.Fatalf("wait for CronWorkflow: %v", err)
		}
	}

	outputRun, err := waitForScheduledWorkflow(
		ctx,
		e2eCluster.dynamic,
		workflowNamespace,
		scheduleE2EOutputName,
		true,
		dispatchWorkflowTimeout,
	)
	if err != nil {
		dumpControllerLogs(t, ctx, octobaNamespace)
		t.Fatalf("wait for schedule output run: %v", err)
	}
	deadLetterRun, err := waitForScheduledWorkflow(
		ctx,
		e2eCluster.dynamic,
		workflowNamespace,
		scheduleE2EDeadLetterName,
		false,
		dispatchWorkflowTimeout,
	)
	if err != nil {
		dumpControllerLogs(t, ctx, octobaNamespace)
		t.Fatalf("wait for schedule dead-letter run: %v", err)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	outputSubject := stream + scheduleE2EOutputSuffix
	output, err := jetstream.GetLastMsg(stream, outputSubject)
	if err != nil {
		t.Fatalf("read output message on %q: %v", outputSubject, err)
	}
	if output.Subject != outputSubject {
		t.Errorf("output subject = %q, want %q", output.Subject, outputSubject)
	}
	if got := string(output.Data); got != scheduleE2EOutputBody {
		t.Errorf("output data = %q, want %q", got, scheduleE2EOutputBody)
	}
	if output.Header.Get(nats.MsgIdHdr) == "" {
		t.Error("output message has no Nats-Msg-Id")
	}

	deadLetterSubject := stream + scheduleE2EDeadLetterSuffix
	deadLetter, err := jetstream.GetLastMsg(stream, deadLetterSubject)
	if err != nil {
		t.Fatalf("read dead letter on %q: %v", deadLetterSubject, err)
	}
	var envelope work.DeadLetterEnvelope
	if err := json.Unmarshal(deadLetter.Data, &envelope); err != nil {
		t.Fatalf("decode schedule dead letter: %v\n%s", err, deadLetter.Data)
	}
	if envelope.Failure.Phase != work.DeadLetterPhaseWork {
		t.Errorf("dead-letter phase = %q, want %q", envelope.Failure.Phase, work.DeadLetterPhaseWork)
	}
	if envelope.Failure.Schedule != scheduleE2EDeadLetterCron {
		t.Errorf("dead-letter schedule = %q, want %q", envelope.Failure.Schedule, scheduleE2EDeadLetterCron)
	}
	if envelope.Failure.Run != deadLetterRun.GetName() {
		t.Errorf("dead-letter run = %q, want %q", envelope.Failure.Run, deadLetterRun.GetName())
	}
	if envelope.Message != nil {
		t.Errorf("dead-letter message = %+v, want none", envelope.Message)
	}
	if got := deadLetter.Header.Get("Octoba-Schedule"); got != scheduleE2EDeadLetterCron {
		t.Errorf("Octoba-Schedule = %q, want %q", got, scheduleE2EDeadLetterCron)
	}
	if got := deadLetter.Header.Get("Octoba-Run"); got != deadLetterRun.GetName() {
		t.Errorf("Octoba-Run = %q, want %q", got, deadLetterRun.GetName())
	}
	if got := deadLetter.Header.Get("Octoba-Stream"); got != "" {
		t.Errorf("Octoba-Stream = %q, want no source message header", got)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"delete",
		"--repo", scheduleE2ERepo,
	)...)

	assertOctobaConfigMissing(t, ctx, workflowNamespace, identity.Identifier)
	for _, name := range cronWorkflowNames {
		assertRepositoryApplyEventuallyNotFound(t, ctx, "CronWorkflow "+name, func() error {
			_, err := e2eCluster.dynamic.Resource(cronWorkflowResource).Namespace(workflowNamespace).Get(ctx, name, metav1.GetOptions{})
			return err
		})
	}
	for _, name := range []string{outputRun.GetName(), deadLetterRun.GetName()} {
		if err := waitForWorkflowMissing(ctx, e2eCluster.dynamic, workflowNamespace, name, dispatchWorkflowTimeout); err != nil {
			t.Errorf("scheduled run %q still exists after delete: %v", name, err)
		}
	}
}

func writeScheduleE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace, stream string) {
	t.Helper()

	command := fmt.Sprintf(`printf '%%s' '%s' > "$RESULT"`, scheduleE2EOutputBody)
	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
schedule:
  %q:
    name: %s
    command:
      - sh
      - -c
      - %q
    out:
      - subject: %s
        env: RESULT
        file: /outputs/processed.json
  %q:
    name: %s
    command: [sh, -c, "exit 7"]
    deadLetter:
      subject: %s
      attempts: 1
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		scheduleE2EOutputCron, scheduleE2EOutputName, command, stream+scheduleE2EOutputSuffix,
		scheduleE2EDeadLetterCron, scheduleE2EDeadLetterName, stream+scheduleE2EDeadLetterSuffix)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, scheduleE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func waitForCronWorkflow(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	timeout time.Duration,
) (*unstructured.Unstructured, error) {
	var cronWorkflow *unstructured.Unstructured
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		current, err := client.Resource(cronWorkflowResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		cronWorkflow = current
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("wait for CronWorkflow %q in namespace %q: %w", name, namespace, err)
	}
	return cronWorkflow, nil
}

func waitForScheduledWorkflow(
	ctx context.Context,
	client dynamic.Interface,
	namespace, schedule string,
	wantSucceeded bool,
	timeout time.Duration,
) (*unstructured.Unstructured, error) {
	var workflow *unstructured.Unstructured
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		list, err := client.Resource(dispatcher.WorkflowResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return false, err
		}
		for index := range list.Items {
			current := &list.Items[index]
			if !strings.HasPrefix(current.GetName(), schedule+"-") {
				continue
			}
			phase := workflowPhase(current)
			if phase != "Succeeded" && phase != "Failed" && phase != "Error" {
				continue
			}
			workflow = current
			if wantSucceeded && phase != "Succeeded" {
				return false, fmt.Errorf(
					"Workflow %q phase = %q%s%s",
					current.GetName(),
					phase,
					workflowStatusDetail(current),
					workflowPodLogs(ctx, namespace, current.GetName()),
				)
			}
			if !wantSucceeded && phase == "Succeeded" {
				return false, fmt.Errorf("Workflow %q succeeded, want a failure", current.GetName())
			}
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return workflow, fmt.Errorf("wait for run of schedule %q in namespace %q: %w", schedule, namespace, err)
	}
	return workflow, nil
}

func TestWaitForCronWorkflow(t *testing.T) {
	cronWorkflow := renderedCronWorkflow("orders", scheduleE2EOutputName)
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{cronWorkflowResource: "CronWorkflowList"},
		cronWorkflow,
	)

	got, err := waitForCronWorkflow(context.Background(), client, "orders", scheduleE2EOutputName, time.Second)
	if err != nil {
		t.Fatalf("waitForCronWorkflow() error = %v", err)
	}
	if got.GetName() != scheduleE2EOutputName {
		t.Errorf("waitForCronWorkflow() name = %q, want %q", got.GetName(), scheduleE2EOutputName)
	}
}

func TestWaitForScheduledWorkflow(t *testing.T) {
	tests := []struct {
		name          string
		phase         string
		wantSucceeded bool
		wantErr       bool
	}{
		{name: "succeeded output run", phase: "Succeeded", wantSucceeded: true},
		{name: "failed dead-letter run", phase: "Failed", wantSucceeded: false},
		{name: "unexpected failure", phase: "Failed", wantSucceeded: true, wantErr: true},
		{name: "unexpected success", phase: "Succeeded", wantSucceeded: false, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			workflow := renderedWorkflow("orders", scheduleE2EOutputName+"-123", test.phase)
			client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
				runtime.NewScheme(),
				map[schema.GroupVersionResource]string{dispatcher.WorkflowResource: "WorkflowList"},
				workflow,
			)

			got, err := waitForScheduledWorkflow(
				context.Background(),
				client,
				"orders",
				scheduleE2EOutputName,
				test.wantSucceeded,
				time.Second,
			)
			if test.wantErr {
				if err == nil {
					t.Fatal("waitForScheduledWorkflow() error = nil, want the unexpected phase")
				}
				return
			}
			if err != nil {
				t.Fatalf("waitForScheduledWorkflow() error = %v", err)
			}
			if got.GetName() != workflow.GetName() {
				t.Errorf("waitForScheduledWorkflow() name = %q, want %q", got.GetName(), workflow.GetName())
			}
		})
	}
}

func renderedCronWorkflow(namespace, name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": apply.CronWorkflowAPIVersion,
		"kind":       apply.CronWorkflowKind,
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": namespace,
		},
	}}
}
