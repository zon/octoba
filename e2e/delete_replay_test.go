//go:build e2e

package e2e

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/subjects"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

const deleteReplayNoWorkflowWindow = 5 * time.Second

type consumerReader interface {
	ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error)
}

func TestDeleteAndReplayOnKind(t *testing.T) {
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
	stateName := apply.RenderStateConfigMapName(identity.Identifier, dispatchE2EConfig)
	consumerName := apply.RenderConsumerName(identity.Identifier, dispatchE2EConfig)

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	if _, err := waitForConsumer(ctx, jetstream, stream, consumerName, dispatchWorkflowTimeout); err != nil {
		t.Fatalf("wait for initial consumer: %v", err)
	}
	dispatcherConfigMap, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, dispatcherName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", dispatcherName, err)
	}
	initialState, err := apply.ReadDispatcherState(dispatcherConfigMap)
	if err != nil {
		t.Fatalf("read dispatcher ConfigMap %q: %v", dispatcherName, err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"delete",
		"--repo", dispatchE2ERepo,
	)...)

	if err := waitForConsumerMissing(ctx, jetstream, stream, consumerName, repositoryApplyTimeout); err != nil {
		t.Fatalf("wait for consumer deletion: %v", err)
	}
	assertConfigMapMissing(t, ctx, octobaNamespace, stateName)
	assertConfigMapMissing(t, ctx, octobaNamespace, dispatcherName)

	sourceSubject := stream + dispatchE2ESourceSuffix
	unmatched, err := jetstream.PublishMsg(&nats.Msg{
		Subject: sourceSubject,
		Header:  nats.Header{"Content-Type": {"application/json"}},
		Data:    []byte(dispatchE2EOutputBody),
	})
	if err != nil {
		t.Fatalf("publish source message after delete: %v", err)
	}
	deletedWorkflow := dispatcher.WorkflowName(dispatchE2EWorkflow, stream, initialState.Epoch, unmatched.Sequence)
	if err := assertNoWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, deletedWorkflow, deleteReplayNoWorkflowWindow); err != nil {
		t.Fatalf("Workflow after delete: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", dispatchE2ERepo,
	)...)

	if _, err := waitForConsumer(ctx, jetstream, stream, consumerName, dispatchWorkflowTimeout); err != nil {
		t.Fatalf("wait for re-applied consumer: %v", err)
	}
	reappliedConfigMap, err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Get(ctx, dispatcherName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get re-applied dispatcher ConfigMap %q: %v", dispatcherName, err)
	}
	reappliedState, err := apply.ReadDispatcherState(reappliedConfigMap)
	if err != nil {
		t.Fatalf("read re-applied dispatcher ConfigMap %q: %v", dispatcherName, err)
	}

	source, err := jetstream.PublishMsg(&nats.Msg{
		Subject: sourceSubject,
		Header:  nats.Header{"Content-Type": {"application/json"}},
		Data:    []byte(dispatchE2EOutputBody),
	})
	if err != nil {
		t.Fatalf("publish source message for replay: %v", err)
	}

	workflowName := dispatcher.WorkflowName(dispatchE2EWorkflow, stream, reappliedState.Epoch, source.Sequence)
	workflow, err := waitForWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, workflowName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for initial replay Workflow: %v", err)
	}
	originalUID := workflow.GetUID()

	outputSubject := stream + dispatchE2EOutputSuffix
	output, err := jetstream.GetLastMsg(stream, outputSubject)
	if err != nil {
		t.Fatalf("read output message on %q: %v", outputSubject, err)
	}
	messageCount := streamMessageCount(t, jetstream, stream)

	if err := e2eCluster.dynamic.Resource(dispatcher.WorkflowResource).Namespace(workflowNamespace).
		Delete(ctx, workflowName, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete Workflow %q before replay: %v", workflowName, err)
	}
	if err := waitForWorkflowMissing(ctx, e2eCluster.dynamic, workflowNamespace, workflowName, dispatchWorkflowTimeout); err != nil {
		t.Fatalf("wait for Workflow deletion: %v", err)
	}

	if err := jetstream.DeleteConsumer(stream, consumerName); err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		t.Fatalf("delete consumer %q: %v", consumerName, err)
	}
	if err := e2eCluster.client.CoreV1().ConfigMaps(octobaNamespace).Delete(ctx, stateName, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete state ConfigMap %q: %v", stateName, err)
	}
	touchConfigMap(t, ctx, octobaNamespace, dispatcherName)

	earliest := earliestActivation(reappliedState.Sequences)
	recreatedConsumer, err := waitForConsumer(ctx, jetstream, stream, consumerName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for recreated consumer: %v", err)
	}
	if recreatedConsumer.Config.OptStartSeq != earliest {
		t.Errorf("recreated consumer start sequence = %d, want earliest activation %d", recreatedConsumer.Config.OptStartSeq, earliest)
	}

	recreatedStateConfigMap, err := waitForStateConfigMap(ctx, octobaNamespace, stateName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for recreated state ConfigMap: %v", err)
	}
	recreatedState, err := dispatcher.ReadStateConfigMap(recreatedStateConfigMap)
	if err != nil {
		t.Fatalf("read recreated state ConfigMap: %v", err)
	}
	if recreatedState.Resume != earliest {
		t.Errorf("recreated state resume = %d, want earliest activation %d", recreatedState.Resume, earliest)
	}

	replayed, err := waitForWorkflow(ctx, e2eCluster.dynamic, workflowNamespace, workflowName, dispatchWorkflowTimeout)
	if err != nil {
		t.Fatalf("wait for replayed Workflow: %v", err)
	}
	if replayed.GetUID() == originalUID {
		t.Errorf("replayed Workflow UID = %q, want a new Workflow", replayed.GetUID())
	}

	replayedOutput, err := jetstream.GetLastMsg(stream, outputSubject)
	if err != nil {
		t.Fatalf("read output message after replay on %q: %v", outputSubject, err)
	}
	if replayedOutput.Sequence != output.Sequence {
		t.Errorf("output sequence after replay = %d, want the replay to keep message %d", replayedOutput.Sequence, output.Sequence)
	}
	if after := streamMessageCount(t, jetstream, stream); after != messageCount {
		t.Errorf("stream messages after replay = %d, want %d with one output message", after, messageCount)
	}
}

func waitForConsumer(
	ctx context.Context,
	reader consumerReader,
	stream, consumer string,
	timeout time.Duration,
) (*nats.ConsumerInfo, error) {
	var info *nats.ConsumerInfo
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		current, err := reader.ConsumerInfo(stream, consumer)
		if errors.Is(err, nats.ErrConsumerNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		info = current
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("wait for consumer %q on stream %q: %w", consumer, stream, err)
	}
	return info, nil
}

func waitForConsumerMissing(
	ctx context.Context,
	reader consumerReader,
	stream, consumer string,
	timeout time.Duration,
) error {
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		_, err := reader.ConsumerInfo(stream, consumer)
		if errors.Is(err, nats.ErrConsumerNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("wait for consumer %q deletion on stream %q: %w", consumer, stream, err)
	}
	return nil
}

func waitForStateConfigMap(
	ctx context.Context,
	namespace, name string,
	timeout time.Duration,
) (*corev1.ConfigMap, error) {
	var configMap *corev1.ConfigMap
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		current, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		configMap = current
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("wait for state ConfigMap %q in namespace %q: %w", name, namespace, err)
	}
	return configMap, nil
}

func waitForWorkflowMissing(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	timeout time.Duration,
) error {
	err := wait.PollUntilContextTimeout(ctx, dispatchPollInterval, timeout, true, func(ctx context.Context) (bool, error) {
		_, err := client.Resource(dispatcher.WorkflowResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("wait for Workflow %q deletion in namespace %q: %w", name, namespace, err)
	}
	return nil
}

func assertNoWorkflow(
	ctx context.Context,
	client dynamic.Interface,
	namespace, name string,
	duration time.Duration,
) error {
	deadline := time.Now().Add(duration)
	for {
		_, err := client.Resource(dispatcher.WorkflowResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			return fmt.Errorf("Workflow %q exists in namespace %q", name, namespace)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(dispatchPollInterval):
		}
	}
}

func touchConfigMap(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get ConfigMap %q to trigger reconcile: %v", name, err)
	}
	if configMap.Annotations == nil {
		configMap.Annotations = make(map[string]string)
	}
	configMap.Annotations["octoba.io/replay"] = "trigger"
	if _, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Update(ctx, configMap, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update ConfigMap %q to trigger reconcile: %v", name, err)
	}
}

func assertConfigMapMissing(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	_, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		t.Errorf("ConfigMap %q still exists in namespace %q", name, namespace)
		return
	}
	if !apierrors.IsNotFound(err) {
		t.Errorf("get ConfigMap %q in namespace %q: %v", name, namespace, err)
	}
}

func earliestActivation(sequences subjects.Sequences) uint64 {
	var earliest uint64
	for _, patterns := range sequences {
		for _, sequence := range patterns {
			if earliest == 0 || sequence < earliest {
				earliest = sequence
			}
		}
	}
	if earliest < 1 {
		return 1
	}
	return earliest
}

func TestEarliestActivation(t *testing.T) {
	tests := []struct {
		name      string
		sequences subjects.Sequences
		want      uint64
	}{
		{name: "empty", want: 1},
		{
			name: "one workflow",
			sequences: subjects.Sequences{
				"orders-created": {"orders.created": 8},
			},
			want: 8,
		},
		{
			name: "lowest across workflows and patterns",
			sequences: subjects.Sequences{
				"orders-created":  {"orders.created": 8, "orders.shipped": 21},
				"orders-refunded": {"orders.refunded": 3},
			},
			want: 3,
		},
		{
			name: "zero becomes one",
			sequences: subjects.Sequences{
				"orders-created": {"orders.created": 0},
			},
			want: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := earliestActivation(test.sequences); got != test.want {
				t.Errorf("earliestActivation() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestAssertNoWorkflow(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{dispatcher.WorkflowResource: "WorkflowList"},
	)

	t.Run("missing", func(t *testing.T) {
		if err := assertNoWorkflow(context.Background(), client, "orders", "orders-created", 0); err != nil {
			t.Errorf("assertNoWorkflow() error = %v", err)
		}
	})

	t.Run("present", func(t *testing.T) {
		workflow := renderedWorkflow("orders", "orders-created", "Running")
		client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
			runtime.NewScheme(),
			map[schema.GroupVersionResource]string{dispatcher.WorkflowResource: "WorkflowList"},
			workflow,
		)
		if err := assertNoWorkflow(context.Background(), client, "orders", "orders-created", 0); err == nil {
			t.Error("assertNoWorkflow() error = nil, want the existing Workflow")
		}
	})
}

type consumerResponse struct {
	info *nats.ConsumerInfo
	err  error
}

type fakeConsumerReader struct {
	responses []consumerResponse
}

func (f *fakeConsumerReader) ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	if len(f.responses) == 0 {
		return nil, nats.ErrConsumerNotFound
	}
	response := f.responses[0]
	f.responses = f.responses[1:]
	return response.info, response.err
}

func TestWaitForConsumer(t *testing.T) {
	reader := &fakeConsumerReader{
		responses: []consumerResponse{
			{err: nats.ErrConsumerNotFound},
			{info: &nats.ConsumerInfo{Name: "octoba-orders"}},
		},
	}

	info, err := waitForConsumer(context.Background(), reader, "octoba", "octoba-orders", time.Second)
	if err != nil {
		t.Fatalf("waitForConsumer() error = %v", err)
	}
	if info.Name != "octoba-orders" {
		t.Errorf("waitForConsumer() name = %q, want octoba-orders", info.Name)
	}
}
