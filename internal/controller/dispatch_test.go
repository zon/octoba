package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/subjects"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDispatchConfigUsesStatusPatternsAndWorkflowSettings(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 40},
		"orders-manual":  {"orders.manual": 50},
	}

	config := DispatchConfig(cfg)
	if config.Epoch != cfg.Status.Epoch {
		t.Errorf("epoch = %q, want %q", config.Epoch, cfg.Status.Epoch)
	}
	if len(config.Workflows) != 2 {
		t.Fatalf("workflows = %d, want 2", len(config.Workflows))
	}

	created := config.Workflows["orders-created"]
	if created.Namespace != cfg.Namespace {
		t.Errorf("namespace = %q, want %q", created.Namespace, cfg.Namespace)
	}
	if !reflect.DeepEqual(created.Patterns, map[string]uint64{"orders.created": 40}) {
		t.Errorf("patterns = %v, want the status activation", created.Patterns)
	}
	if created.DeadLetter != "orders.failed" {
		t.Errorf("dead letter = %q, want orders.failed", created.DeadLetter)
	}

	manual := config.Workflows["orders-manual"]
	if manual.Patterns["orders.manual"] != 50 {
		t.Errorf("manual patterns = %v, want the status activation", manual.Patterns)
	}
}

func TestDispatchMessageCreatesWorkflowForEachMatchingWorkflow(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Spec.Triggers = append(
		cfg.Spec.Triggers,
		apply.OctobaWorkflow{Name: "orders-any", Subjects: []string{"orders.*"}},
		apply.OctobaWorkflow{Name: "orders-late", Subjects: []string{"orders.created"}},
	)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
		"orders-any":     {"orders.*": 10},
		"orders-late":    {"orders.created": 20},
	}

	workflows := newRecordingWorkflowCreator()
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:  "orders.created",
		Sequence: 15,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged")
	}
	wantMatched := []string{"orders-any", "orders-created"}
	if !reflect.DeepEqual(result.Matched, wantMatched) {
		t.Errorf("matched workflows = %v, want %v", result.Matched, wantMatched)
	}
	if !workflows.has("orders-any") || !workflows.has("orders-created") {
		t.Errorf("created workflows = %v, want orders-any and orders-created", workflows.all())
	}
	if workflows.has("orders-manual") {
		t.Error("orders-manual Workflow was created for a non-matching subject")
	}
	if workflows.has("orders-late") {
		t.Error("orders-late Workflow was created before its activation sequence")
	}
}

func TestDispatchMessageCreatesTemplateWorkflowWithParameters(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Spec.Triggers = append(
		cfg.Spec.Triggers,
		apply.OctobaWorkflow{Name: "orders-any", Subjects: []string{"orders.*"}},
	)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
		"orders-any":     {"orders.*": 10},
	}

	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			dispatcher.WorkflowResource: "WorkflowList",
		},
	)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  dispatcher.NewWorkflowClient(dynamicClient),
	}
	message := dispatcher.Message{Subject: "orders.created", Sequence: 15}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged")
	}

	for _, workflowName := range []string{"orders-any", "orders-created"} {
		name := dispatcher.WorkflowName(workflowName, "octoba", cfg.Status.Epoch, message.Sequence)
		workflow, err := dynamicClient.Resource(dispatcher.WorkflowResource).
			Namespace(cfg.Namespace).
			Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get Workflow %q: %v", name, err)
		}

		template, found, err := unstructured.NestedString(workflow.Object, "spec", "workflowTemplateRef", "name")
		if err != nil || !found || template != workflowName {
			t.Errorf("Workflow %q template = %q, %t, %v, want %q", name, template, found, err, workflowName)
		}

		parameters, found, err := unstructured.NestedSlice(workflow.Object, "spec", "arguments", "parameters")
		if err != nil || !found {
			t.Fatalf("read Workflow %q parameters: found %t, error %v", name, found, err)
		}
		got := make(map[string]string, len(parameters))
		for _, parameter := range parameters {
			value, ok := parameter.(map[string]any)
			if !ok {
				t.Fatalf("Workflow %q parameter = %v, want an object", name, parameter)
			}
			got[fmt.Sprint(value["name"])] = fmt.Sprint(value["value"])
		}
		want := map[string]string{
			"stream":    "octoba",
			"epoch":     cfg.Status.Epoch,
			"sequence":  strconv.FormatUint(message.Sequence, 10),
			"subject":   message.Subject,
			"namespace": cfg.Namespace,
			"name":      workflowName,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Workflow %q parameters = %v, want %v", name, got, want)
		}
	}
}

func TestDispatchMessageWorkflowNameFitsKubernetesLimit(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	configuredName := strings.Repeat("a", 63)
	cfg.Spec.Triggers = []apply.OctobaWorkflow{{
		Name:     configuredName,
		Subjects: []string{"orders.created"},
	}}
	cfg.Status.Patterns = subjects.Sequences{
		configuredName: {"orders.created": 10},
	}

	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			dispatcher.WorkflowResource: "WorkflowList",
		},
	)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  dispatcher.NewWorkflowClient(dynamicClient),
	}
	message := dispatcher.Message{Subject: "orders.created", Sequence: 15}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged")
	}

	wantName := dispatcher.WorkflowName(configuredName, "octoba", cfg.Status.Epoch, message.Sequence)
	workflow, err := dynamicClient.Resource(dispatcher.WorkflowResource).
		Namespace(cfg.Namespace).
		Get(context.Background(), wantName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Workflow %q: %v", wantName, err)
	}
	if workflow.GetName() != wantName {
		t.Errorf("Workflow name = %q, want %q", workflow.GetName(), wantName)
	}
	if len(workflow.GetName()) > 63 {
		t.Errorf("Workflow name %q has length %d, want at most 63", workflow.GetName(), len(workflow.GetName()))
	}
	if workflow.GetName() == configuredName {
		t.Errorf("Workflow name = %q, want a truncated name with a hash", workflow.GetName())
	}
}

func TestDispatchMessageRedeliveryReusesExistingWorkflow(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}

	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			dispatcher.WorkflowResource: "WorkflowList",
		},
	)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  dispatcher.NewWorkflowClient(dynamicClient),
	}
	message := dispatcher.Message{Subject: "orders.created", Sequence: 42}

	first, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("first dispatchMessage() error = %v", err)
	}
	second, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("second dispatchMessage() error = %v", err)
	}
	if !first.Acknowledged || !second.Acknowledged {
		t.Errorf("acknowledged = %t/%t, want both true", first.Acknowledged, second.Acknowledged)
	}

	if creates := countWorkflowCreates(dynamicClient); creates != 1 {
		t.Errorf("Workflow create actions = %d, want the redelivery to find the existing Workflow", creates)
	}
	workflows, err := dynamicClient.Resource(dispatcher.WorkflowResource).
		Namespace(cfg.Namespace).
		List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list Workflows: %v", err)
	}
	if len(workflows.Items) != 1 {
		t.Errorf("Workflows = %d, want one", len(workflows.Items))
	}
}

func TestDispatchMessageRetriesUntilWorkflowIsCreated(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
		Attempts:   3,
		Timeout:    time.Hour,
		Clock:      dispatchTestClock{now: now},
	}
	message := dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  1,
	}

	first, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err == nil {
		t.Fatal("first dispatchMessage() error = nil, want the create failure")
	}
	if first.Acknowledged {
		t.Error("message was acknowledged before the retry")
	}

	delete(workflows.failures, "orders-created")
	message.Delivery = 2
	second, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("second dispatchMessage() error = %v", err)
	}
	if !second.Acknowledged {
		t.Error("message was not acknowledged after the retry succeeded")
	}
	if creates := workflows.createCount("orders-created"); creates != 2 {
		t.Errorf("Workflow create calls = %d, want one failure and one retry", creates)
	}
}

func TestDispatchServiceRetriesUntilAttemptsRunOut(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)
	jetstream, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	stream, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.>"},
	})
	if err != nil {
		t.Fatalf("add stream: %v", err)
	}
	consumer := ConsumerName(testConfig())
	if _, err := jetstream.AddConsumer("octoba", &nats.ConsumerConfig{
		Durable:        consumer,
		Name:           consumer,
		AckPolicy:      nats.AckExplicitPolicy,
		MaxAckPending:  1,
		FilterSubjects: []string{"orders.created", "orders.manual"},
	}); err != nil {
		t.Fatalf("add consumer: %v", err)
	}

	cfg := testConfig()
	cfg.Status.Consumer = consumer
	cfg.Status.Epoch = stream.Created.UTC().Format(time.RFC3339)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 1},
		"orders-manual":  {"orders.manual": 1},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{}
	service := &DispatchService{
		Messages:    &natsStream{conn: conn, jetstream: jetstream},
		StreamName:  "octoba",
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Attempts:    2,
		Timeout:     time.Hour,
		Logger:      log.New(io.Discard, "", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()

	published, err := jetstream.Publish("orders.created", []byte(`{"order":123}`))
	if err != nil {
		t.Fatalf("publish message: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := jetstream.ConsumerInfo("octoba", consumer)
		if err != nil {
			t.Fatalf("read consumer: %v", err)
		}
		if info.AckFloor.Stream >= published.Sequence {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("message was not acknowledged after the attempts ran out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if creates := workflows.createCount("orders-created"); creates != 2 {
		t.Errorf("Workflow create calls = %d, want one per allowed attempt", creates)
	}
	if len(deadLetters.list()) != 1 {
		t.Errorf("published %d dead letters, want 1", len(deadLetters.list()))
	}
}

func TestDispatchMessageAttemptsExhaustedPublishesDeadLetter(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName:  "octoba",
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Attempts:    2,
		Timeout:     time.Hour,
		Clock:       dispatchTestClock{now: now},
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the attempts ran out")
	}
	if len(deadLetters.list()) != 1 {
		t.Fatalf("published %d dead letters, want 1", len(deadLetters.list()))
	}
	deadLetter := deadLetters.list()[0]
	if deadLetter.Workflow != "orders-created" || deadLetter.Attempt != 2 {
		t.Errorf("dead letter = %+v, want orders-created at attempt 2", deadLetter)
	}
	if creates := workflows.createCount("orders-created"); creates != 1 {
		t.Errorf("Workflow create calls = %d, want only the last allowed attempt", creates)
	}
}

func TestDispatchMessageAttemptsExhaustedAbandonsWorkflowWithoutDeadLetter(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].DeadLetter = nil
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	metrics := &dispatchTestMetrics{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
		Metrics:    metrics,
		Attempts:   2,
		Timeout:    time.Hour,
		Clock:      dispatchTestClock{now: now},
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message was not acknowledged after the workflow was abandoned")
	}
	if !reflect.DeepEqual(metrics.abandonedList(), []string{"orders-created"}) {
		t.Errorf("abandoned = %v, want [orders-created]", metrics.abandonedList())
	}
	if !reflect.DeepEqual(result.Abandoned, []string{"orders-created"}) {
		t.Errorf("result abandoned = %v, want [orders-created]", result.Abandoned)
	}
}

func TestDispatchMessageTerminalResolutionHandlesEveryUnresolvedWorkflow(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		delivery    int
		timestamp   time.Time
		wantAttempt int
	}{
		{
			name:        "attempts exhausted",
			delivery:    3,
			timestamp:   now.Add(-time.Minute),
			wantAttempt: 2,
		},
		{
			name:        "deadline passed",
			delivery:    1,
			timestamp:   now.Add(-2 * time.Hour),
			wantAttempt: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Spec.Triggers[1].Subjects = []string{"orders.created"}
			cfg.Spec.Triggers[1].DeadLetter = nil
			cfg.Status.Patterns = subjects.Sequences{
				"orders-created": {"orders.created": 10},
				"orders-manual":  {"orders.created": 10},
			}
			workflows := newRecordingWorkflowCreator()
			workflows.failures["orders-created"] = errors.New("create failed")
			workflows.failures["orders-manual"] = errors.New("create failed")
			deadLetters := &dispatchTestDeadLetters{}
			metrics := &dispatchTestMetrics{}
			service := &DispatchService{
				StreamName:  "octoba",
				Workflows:   workflows,
				DeadLetters: deadLetters,
				Metrics:     metrics,
				Attempts:    2,
				Timeout:     time.Hour,
				Clock:       dispatchTestClock{now: now},
			}

			result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
				Subject:   "orders.created",
				Sequence:  42,
				Timestamp: tc.timestamp,
				Delivery:  tc.delivery,
			})
			if err != nil {
				t.Fatalf("dispatchMessage() error = %v", err)
			}
			if !result.Acknowledged {
				t.Error("message was not acknowledged after every workflow resolved")
			}
			if !reflect.DeepEqual(result.Matched, []string{"orders-created", "orders-manual"}) {
				t.Errorf("matched = %v, want both workflows", result.Matched)
			}
			if !reflect.DeepEqual(result.DeadLettered, []string{"orders-created"}) {
				t.Errorf("dead-lettered = %v, want [orders-created]", result.DeadLettered)
			}
			if !reflect.DeepEqual(result.Abandoned, []string{"orders-manual"}) {
				t.Errorf("abandoned = %v, want [orders-manual]", result.Abandoned)
			}
			if !reflect.DeepEqual(result.Resolved, []string{"orders-created", "orders-manual"}) {
				t.Errorf("resolved = %v, want both workflows", result.Resolved)
			}
			if len(deadLetters.list()) != 1 {
				t.Fatalf("published %d dead letters, want 1", len(deadLetters.list()))
			}
			deadLetter := deadLetters.list()[0]
			if deadLetter.Workflow != "orders-created" || deadLetter.Attempt != tc.wantAttempt {
				t.Errorf("dead letter = %+v, want orders-created at attempt %d", deadLetter, tc.wantAttempt)
			}
			if !reflect.DeepEqual(metrics.abandonedList(), []string{"orders-manual"}) {
				t.Errorf("abandoned metrics = %v, want [orders-manual]", metrics.abandonedList())
			}
			if len(metrics.deadLetterFailedList()) != 0 {
				t.Errorf("dead-letter failed metrics = %v, want none", metrics.deadLetterFailedList())
			}
			if creates := workflows.createCount("orders-created") + workflows.createCount("orders-manual"); creates != 0 {
				t.Errorf("Workflow create calls = %d, want none after terminal resolution", creates)
			}
		})
	}
}

func TestDispatchMessageTimeoutStopsCreatingWorkflows(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName:  "octoba",
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Attempts:    5,
		Timeout:     time.Hour,
		Clock:       dispatchTestClock{now: now},
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-2 * time.Hour),
		Delivery:  1,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("timed-out message was not acknowledged")
	}
	if creates := workflows.createCount("orders-created"); creates != 0 {
		t.Errorf("Workflow create calls = %d, want none after the deadline", creates)
	}
	if len(deadLetters.list()) != 1 {
		t.Errorf("published %d dead letters, want 1", len(deadLetters.list()))
	}
}

func TestDispatchRestartKeepsDeliveryCount(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: now.Add(-time.Minute),
		Delivery:  2,
	}
	restarted := func() *DispatchService {
		return &DispatchService{
			StreamName:  "octoba",
			Workflows:   workflows,
			DeadLetters: deadLetters,
			Attempts:    3,
			Timeout:     time.Hour,
			Clock:       dispatchTestClock{now: now},
		}
	}

	first, err := restarted().dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err == nil {
		t.Fatal("first dispatchMessage() error = nil, want the create failure")
	}
	if first.Acknowledged {
		t.Error("delivery below the attempt limit was acknowledged")
	}

	// The restarted service sees the delivery count NATS kept.
	message.Delivery = 3
	result, err := restarted().dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("restarted dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message at the kept delivery count was not acknowledged")
	}
	if len(deadLetters.list()) != 1 {
		t.Errorf("published %d dead letters, want the kept count to reach the limit", len(deadLetters.list()))
	}
	if creates := workflows.createCount("orders-created"); creates != 2 {
		t.Errorf("Workflow create calls = %d, want the failure and the last attempt", creates)
	}
}

func TestDispatchRestartKeepsDeadlineFromSourceTimestamp(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{}
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	message := dispatcher.Message{
		Subject:   "orders.created",
		Sequence:  42,
		Timestamp: start,
		Delivery:  1,
	}
	restarted := func(now time.Time) *DispatchService {
		return &DispatchService{
			StreamName:  "octoba",
			Workflows:   workflows,
			DeadLetters: deadLetters,
			Attempts:    5,
			Timeout:     time.Hour,
			Clock:       dispatchTestClock{now: now},
		}
	}

	if _, err := restarted(start).dispatchMessage(context.Background(), DispatchConfig(cfg), message); err == nil {
		t.Fatal("first dispatchMessage() error = nil, want the create failure")
	}

	// A restart measures the timeout from the source timestamp, not the restart time.
	message.Delivery = 2
	result, err := restarted(start.Add(2*time.Hour)).dispatchMessage(context.Background(), DispatchConfig(cfg), message)
	if err != nil {
		t.Fatalf("restarted dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("timed-out message was not acknowledged")
	}
	if creates := workflows.createCount("orders-created"); creates != 1 {
		t.Errorf("Workflow create calls = %d, want no create after the source deadline", creates)
	}
	if len(deadLetters.list()) != 1 {
		t.Errorf("published %d dead letters, want 1", len(deadLetters.list()))
	}
}

func TestDispatchServiceNaksUnresolvedMessageWithBoundedBackoff(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
		Timeout:    time.Hour,
		Clock:      dispatchTestClock{now: now},
	}

	for _, delivery := range []int{1, 2, 3, 5, 100} {
		t.Run(strconv.Itoa(delivery), func(t *testing.T) {
			message, replies := newDispatchReplyMessage(
				t,
				conn,
				"orders.created",
				42,
				delivery,
				now.Add(-time.Minute),
			)
			service.handleMessage(context.Background(), DispatchConfig(cfg), message)

			response := nextDispatchReply(t, replies)
			delay, err := dispatchNakDelay(response)
			if err != nil {
				t.Fatalf("reply %q: %v", response, err)
			}
			if want := dispatcher.NakDelay(delivery); delay != want {
				t.Errorf("NAK delay = %s, want %s for delivery %d", delay, want, delivery)
			}
			if delay <= 0 || delay > time.Minute {
				t.Errorf("NAK delay = %s, want a positive delay of at most one minute", delay)
			}
		})
	}
}

func TestDispatchServiceAcknowledgesMessageAfterEveryWorkflowResolves(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	cfg := testConfig()
	cfg.Spec.Triggers[1].Subjects = []string{"orders.created"}
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.created": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-manual"] = errors.New("create failed")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
		Attempts:   5,
		Timeout:    time.Hour,
		Clock:      dispatchTestClock{now: now},
	}

	first, firstReplies := newDispatchReplyMessage(
		t,
		conn,
		"orders.created",
		42,
		1,
		now.Add(-time.Minute),
	)
	service.handleMessage(context.Background(), DispatchConfig(cfg), first)
	firstResponse := nextDispatchReply(t, firstReplies)
	if _, err := dispatchNakDelay(firstResponse); err != nil {
		t.Fatalf("first reply = %q, want a NAK while a workflow is unresolved", firstResponse)
	}

	delete(workflows.failures, "orders-manual")
	second, secondReplies := newDispatchReplyMessage(
		t,
		conn,
		"orders.created",
		42,
		2,
		now.Add(-time.Minute),
	)
	service.handleMessage(context.Background(), DispatchConfig(cfg), second)
	if response := nextDispatchReply(t, secondReplies); response != "+ACK" {
		t.Errorf("second reply = %q, want an acknowledgment after every workflow resolved", response)
	}
	if creates := workflows.createCount("orders-created"); creates != 1 {
		t.Errorf("Workflow create calls = %d, want the resolved workflow to stay untouched", creates)
	}
	if creates := workflows.createCount("orders-manual"); creates != 2 {
		t.Errorf("Workflow create calls = %d, want one failure and one retry", creates)
	}
}

func TestDispatchServiceDoesNotAcknowledgeFailedDeadLetterBeforeDeadline(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{err: errors.New("publish failed")}
	metrics := &dispatchTestMetrics{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName:  "octoba",
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Metrics:     metrics,
		Attempts:    2,
		Timeout:     time.Hour,
		Clock:       dispatchTestClock{now: now},
	}

	first, firstReplies := newDispatchReplyMessage(
		t,
		conn,
		"orders.created",
		42,
		2,
		now.Add(-time.Minute),
	)
	service.handleMessage(context.Background(), DispatchConfig(cfg), first)
	firstResponse := nextDispatchReply(t, firstReplies)
	if _, err := dispatchNakDelay(firstResponse); err != nil {
		t.Fatalf("first reply = %q, want a NAK after the dead-letter publish failed", firstResponse)
	}
	if len(deadLetters.list()) != 0 {
		t.Errorf("published %d dead letters after the failure, want none", len(deadLetters.list()))
	}
	if len(metrics.deadLetterFailedList()) != 0 {
		t.Errorf("dead-letter failed metrics = %v, want none before the deadline", metrics.deadLetterFailedList())
	}

	deadLetters.err = nil
	second, secondReplies := newDispatchReplyMessage(
		t,
		conn,
		"orders.created",
		42,
		3,
		now.Add(-time.Minute),
	)
	service.handleMessage(context.Background(), DispatchConfig(cfg), second)
	if response := nextDispatchReply(t, secondReplies); response != "+ACK" {
		t.Errorf("second reply = %q, want an acknowledgment after the publish retry", response)
	}
	if len(deadLetters.list()) != 1 {
		t.Errorf("published %d dead letters, want 1", len(deadLetters.list()))
	}
	if creates := workflows.createCount("orders-created"); creates != 1 {
		t.Errorf("Workflow create calls = %d, want none after the attempts ran out", creates)
	}
}

func TestDispatchServiceAcknowledgesFailedDeadLetterAfterDeadline(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	workflows := newRecordingWorkflowCreator()
	workflows.failures["orders-created"] = errors.New("create failed")
	deadLetters := &dispatchTestDeadLetters{err: errors.New("publish failed")}
	metrics := &dispatchTestMetrics{}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	service := &DispatchService{
		StreamName:  "octoba",
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Metrics:     metrics,
		Attempts:    5,
		Timeout:     time.Hour,
		Clock:       dispatchTestClock{now: now},
	}

	message, replies := newDispatchReplyMessage(
		t,
		conn,
		"orders.created",
		42,
		1,
		now.Add(-2*time.Hour),
	)
	service.handleMessage(context.Background(), DispatchConfig(cfg), message)
	if response := nextDispatchReply(t, replies); response != "+ACK" {
		t.Errorf("reply = %q, want an acknowledgment at the deadline", response)
	}
	if len(deadLetters.list()) != 0 {
		t.Errorf("published %d dead letters, want the failed publish", len(deadLetters.list()))
	}
	if !reflect.DeepEqual(metrics.deadLetterFailedList(), []string{"orders-created"}) {
		t.Errorf("dead-letter failed metrics = %v, want [orders-created]", metrics.deadLetterFailedList())
	}
}

func newDispatchReplyMessage(
	t *testing.T,
	conn *nats.Conn,
	subject string,
	sequence uint64,
	delivery int,
	timestamp time.Time,
) (*nats.Msg, *nats.Subscription) {
	t.Helper()

	reply := fmt.Sprintf(
		"$JS.ACK.octoba.consumer.%d.%d.%d.%d.0",
		delivery,
		sequence,
		delivery,
		timestamp.UnixNano(),
	)
	subscription, err := conn.SubscribeSync(reply)
	if err != nil {
		t.Fatalf("subscribe to acknowledgment reply: %v", err)
	}
	if err := conn.Flush(); err != nil {
		t.Fatalf("flush acknowledgment subscription: %v", err)
	}
	t.Cleanup(func() {
		_ = subscription.Unsubscribe()
	})

	return &nats.Msg{
		Subject: subject,
		Reply:   reply,
		Sub:     subscription,
		Data:    []byte(`{"order":123}`),
	}, subscription
}

func nextDispatchReply(t *testing.T, subscription *nats.Subscription) string {
	t.Helper()

	message, err := subscription.NextMsg(time.Second)
	if err != nil {
		t.Fatalf("read acknowledgment reply: %v", err)
	}
	return string(message.Data)
}

func dispatchNakDelay(response string) (time.Duration, error) {
	const prefix = "-NAK "
	if !strings.HasPrefix(response, prefix) {
		return 0, fmt.Errorf("response %q is not a NAK", response)
	}

	var payload struct {
		Delay int64 `json:"delay"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(response, prefix)), &payload); err != nil {
		return 0, fmt.Errorf("decode NAK delay: %w", err)
	}
	return time.Duration(payload.Delay), nil
}

func countWorkflowCreates(client *dynamicfake.FakeDynamicClient) int {
	creates := 0
	for _, action := range client.Actions() {
		if action.GetVerb() == "create" && action.GetResource() == dispatcher.WorkflowResource {
			creates++
		}
	}
	return creates
}

func TestDispatchMessageAcknowledgesMessageWithoutMatchingWorkflow(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 1},
		"orders-manual":  {"orders.manual": 1},
	}

	workflows := newRecordingWorkflowCreator()
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:  "billing.created",
		Sequence: 42,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("non-matching message was not acknowledged")
	}
	if len(result.Matched) != 0 || len(result.Created) != 0 {
		t.Errorf("result = %+v, want no matched or created workflows", result)
	}
	if len(workflows.all()) != 0 {
		t.Errorf("created %d Workflows, want none", len(workflows.all()))
	}
}

func TestDispatchMessageAcknowledgesMessageBeforeActivation(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 100},
		"orders-manual":  {"orders.manual": 100},
	}

	workflows := newRecordingWorkflowCreator()
	service := &DispatchService{
		StreamName: "octoba",
		Workflows:  workflows,
	}

	result, err := service.dispatchMessage(context.Background(), DispatchConfig(cfg), dispatcher.Message{
		Subject:  "orders.created",
		Sequence: 99,
	})
	if err != nil {
		t.Fatalf("dispatchMessage() error = %v", err)
	}
	if !result.Acknowledged {
		t.Error("message before its activation sequence was not acknowledged")
	}
	if len(result.Matched) != 0 || len(workflows.all()) != 0 {
		t.Errorf("result = %+v with %d Workflows, want no match", result, len(workflows.all()))
	}
}

func TestDispatchServiceCreatesWorkflowForConsumerMessage(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)
	jetstream, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	stream, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.>"},
	})
	if err != nil {
		t.Fatalf("add stream: %v", err)
	}
	consumer := ConsumerName(testConfig())
	if _, err := jetstream.AddConsumer("octoba", &nats.ConsumerConfig{
		Durable:        consumer,
		Name:           consumer,
		AckPolicy:      nats.AckExplicitPolicy,
		MaxAckPending:  1,
		FilterSubjects: []string{"orders.created", "orders.manual"},
	}); err != nil {
		t.Fatalf("add consumer: %v", err)
	}

	cfg := testConfig()
	cfg.Status.Consumer = consumer
	cfg.Status.Epoch = stream.Created.UTC().Format(time.RFC3339)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 1},
		"orders-manual":  {"orders.manual": 1},
	}
	workflows := newRecordingWorkflowCreator()
	service := &DispatchService{
		Messages:   &natsStream{conn: conn, jetstream: jetstream},
		StreamName: "octoba",
		Workflows:  workflows,
		Attempts:   5,
		Timeout:    time.Hour,
		Logger:     log.New(io.Discard, "", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()

	published, err := jetstream.Publish("orders.created", []byte(`{"order":123}`))
	if err != nil {
		t.Fatalf("publish message: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for !workflows.has("orders-created") {
		if time.Now().After(deadline) {
			t.Fatal("matching Workflow was not created")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if workflows.has("orders-manual") {
		t.Error("non-matching Workflow was created")
	}

	workflow := workflows.workflow("orders-created")
	wantName := dispatcher.WorkflowName("orders-created", "octoba", cfg.Status.Epoch, published.Sequence)
	if workflow.Name != wantName {
		t.Errorf("Workflow name = %q, want %q", workflow.Name, wantName)
	}
	if workflow.Namespace != cfg.Namespace || workflow.Template != "orders-created" {
		t.Errorf("Workflow = %+v, want template orders-created in %s", workflow, cfg.Namespace)
	}
	wantParameters := map[string]string{
		"stream":    "octoba",
		"epoch":     cfg.Status.Epoch,
		"sequence":  strconv.FormatUint(published.Sequence, 10),
		"subject":   "orders.created",
		"namespace": cfg.Namespace,
		"name":      "orders-created",
	}
	if !reflect.DeepEqual(workflow.Parameters, wantParameters) {
		t.Errorf("Workflow parameters = %v, want %v", workflow.Parameters, wantParameters)
	}

	for {
		info, err := jetstream.ConsumerInfo("octoba", consumer)
		if err != nil {
			t.Fatalf("read consumer: %v", err)
		}
		if info.AckFloor.Stream >= published.Sequence {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("message was not acknowledged after the Workflow was created")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDispatchServiceAcknowledgesMessageWithoutMatchingWorkflow(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)
	jetstream, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	stream, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.>"},
	})
	if err != nil {
		t.Fatalf("add stream: %v", err)
	}
	consumer := ConsumerName(testConfig())
	if _, err := jetstream.AddConsumer("octoba", &nats.ConsumerConfig{
		Durable:        consumer,
		Name:           consumer,
		AckPolicy:      nats.AckExplicitPolicy,
		MaxAckPending:  1,
		FilterSubjects: []string{"orders.>"},
	}); err != nil {
		t.Fatalf("add consumer: %v", err)
	}

	cfg := testConfig()
	cfg.Status.Consumer = consumer
	cfg.Status.Epoch = stream.Created.UTC().Format(time.RFC3339)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 1},
		"orders-manual":  {"orders.manual": 1},
	}
	workflows := newRecordingWorkflowCreator()
	service := &DispatchService{
		Messages:   &natsStream{conn: conn, jetstream: jetstream},
		StreamName: "octoba",
		Workflows:  workflows,
		Attempts:   5,
		Timeout:    time.Hour,
		Logger:     log.New(io.Discard, "", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()

	published, err := jetstream.Publish("orders.shipped", []byte(`{"order":123}`))
	if err != nil {
		t.Fatalf("publish message: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := jetstream.ConsumerInfo("octoba", consumer)
		if err != nil {
			t.Fatalf("read consumer: %v", err)
		}
		if info.AckFloor.Stream >= published.Sequence {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("non-matching message was not acknowledged")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(workflows.all()) != 0 {
		t.Errorf("created %d Workflows for a non-matching message, want none", len(workflows.all()))
	}
}

func TestControllerReconcileStartsDispatchForConfig(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)
	jetstream, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	if _, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.created", "orders.manual"},
	}); err != nil {
		t.Fatalf("add stream: %v", err)
	}

	cfg := testConfig()
	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, cfg),
	)
	stream := &natsStream{conn: conn, jetstream: jetstream}
	workflows := newRecordingWorkflowCreator()
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
		Stream:     &natsStreamClient{natsStream: stream},
		Consumers:  stream,
		Messages:   stream,
		Workflows:  workflows,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := controller.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	defer controller.Dispatch.StopAll()

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(ctx, cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}

	published, err := jetstream.Publish("orders.created", []byte(`{"order":123}`))
	if err != nil {
		t.Fatalf("publish message: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for !workflows.has("orders-created") {
		if time.Now().After(deadline) {
			t.Fatal("reconciled config did not create a Workflow")
		}
		time.Sleep(10 * time.Millisecond)
	}
	wantName := dispatcher.WorkflowName(
		"orders-created",
		"octoba",
		reconciled.Status.Epoch,
		published.Sequence,
	)
	if got := workflows.workflow("orders-created").Name; got != wantName {
		t.Errorf("Workflow name = %q, want %q", got, wantName)
	}
}

func startControllerNATS(t *testing.T) *natsserver.Server {
	t.Helper()
	return startControllerNATSPort(t, -1)
}

func startControllerNATSPort(t *testing.T, port int) *natsserver.Server {
	t.Helper()

	server, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      port,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("create NATS server: %v", err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		t.Fatal("NATS server did not become ready")
	}
	t.Cleanup(server.Shutdown)
	return server
}

type recordingWorkflowCreator struct {
	mu        sync.Mutex
	workflows map[string]dispatcher.Workflow
	failures  map[string]error
	creates   map[string]int
}

func newRecordingWorkflowCreator() *recordingWorkflowCreator {
	return &recordingWorkflowCreator{
		workflows: make(map[string]dispatcher.Workflow),
		failures:  make(map[string]error),
		creates:   make(map[string]int),
	}
}

func (c *recordingWorkflowCreator) CreateWorkflow(_ context.Context, workflow dispatcher.Workflow) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.creates[workflow.Template]++
	if err := c.failures[workflow.Template]; err != nil {
		return err
	}
	c.workflows[workflow.Template] = workflow
	return nil
}

func (c *recordingWorkflowCreator) WorkflowExists(_ context.Context, name, namespace string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, workflow := range c.workflows {
		if workflow.Name == name && workflow.Namespace == namespace {
			return true, nil
		}
	}
	return false, nil
}

func (c *recordingWorkflowCreator) has(template string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	_, ok := c.workflows[template]
	return ok
}

func (c *recordingWorkflowCreator) workflow(template string) dispatcher.Workflow {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.workflows[template]
}

func (c *recordingWorkflowCreator) createCount(template string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.creates[template]
}

func (c *recordingWorkflowCreator) all() map[string]dispatcher.Workflow {
	c.mu.Lock()
	defer c.mu.Unlock()

	copied := make(map[string]dispatcher.Workflow, len(c.workflows))
	for name, workflow := range c.workflows {
		copied[name] = workflow
	}
	return copied
}

type dispatchTestClock struct {
	now time.Time
}

func (c dispatchTestClock) Now() time.Time {
	return c.now
}

type dispatchTestDeadLetters struct {
	mu        sync.Mutex
	published []dispatcher.DispatchDeadLetter
	err       error
}

func (p *dispatchTestDeadLetters) PublishDispatchDeadLetter(
	_ context.Context,
	deadLetter dispatcher.DispatchDeadLetter,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err != nil {
		return p.err
	}
	p.published = append(p.published, deadLetter)
	return nil
}

func (p *dispatchTestDeadLetters) list() []dispatcher.DispatchDeadLetter {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]dispatcher.DispatchDeadLetter(nil), p.published...)
}

type dispatchTestMetrics struct {
	mu               sync.Mutex
	abandoned        []string
	deadLetterFailed []string
}

func (m *dispatchTestMetrics) IncDispatchAbandoned(workflow string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.abandoned = append(m.abandoned, workflow)
}

func (m *dispatchTestMetrics) IncDeadLetterFailed(workflow string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.deadLetterFailed = append(m.deadLetterFailed, workflow)
}

func (m *dispatchTestMetrics) abandonedList() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]string(nil), m.abandoned...)
}

func (m *dispatchTestMetrics) deadLetterFailedList() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]string(nil), m.deadLetterFailed...)
}

func TestDispatchServiceStopsAfterConsumerDeletionAndRestartsWhenRecreated(t *testing.T) {
	cfg := testConfig()
	consumer := ConsumerName(cfg)
	cfg.Status.Consumer = consumer
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	first := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, stream, 1)
	subscription := stream.subscription(consumer)
	if subscription == nil {
		t.Fatalf("consumer %q was not subscribed", consumer)
	}

	stream.fail(consumer, nats.ErrConsumerNotFound)
	waitForDispatchLoopDone(t, first)
	waitForDispatchLoopCount(t, service, 0)
	if !subscription.isUnsubscribed() {
		t.Error("subscription was not unsubscribed after the consumer was deleted")
	}

	service.Sync(ctx, cfg)
	second := waitForDispatchLoop(t, service, dispatchKey(cfg))
	if second == first {
		t.Error("dispatch did not restart after the consumer was recreated")
	}
	waitForLifecycleSubscriptions(t, stream, 2)
	if got := stream.lastConsumer(); got != consumer {
		t.Errorf("subscribed consumer = %q, want %q", got, consumer)
	}
}

func TestDispatchServiceStopsOnPermanentFetchErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "consumer not found", err: nats.ErrConsumerNotFound},
		{name: "consumer deleted", err: nats.ErrConsumerDeleted},
		{name: "bad subscription", err: nats.ErrBadSubscription},
		{name: "subscription closed", err: nats.ErrSubscriptionClosed},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig()
			consumer := ConsumerName(cfg)
			cfg.Status.Consumer = consumer
			cfg.Status.Patterns = subjects.Sequences{
				"orders-created": {"orders.created": 10},
				"orders-manual":  {"orders.manual": 10},
			}
			stream := newLifecycleMessageStream()
			service := &DispatchService{
				Messages:   stream,
				StreamName: "octoba",
				Workflows:  newRecordingWorkflowCreator(),
				Attempts:   5,
				Timeout:    time.Hour,
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			service.Sync(ctx, cfg)
			defer service.StopAll()
			loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
			waitForLifecycleSubscriptions(t, stream, 1)

			stream.fail(consumer, test.err)
			waitForDispatchLoopDone(t, loop)
			waitForDispatchLoopCount(t, service, 0)
		})
	}
}

func TestDispatchServiceRetriesTransientFetchErrors(t *testing.T) {
	cfg := testConfig()
	consumer := ConsumerName(cfg)
	cfg.Status.Consumer = consumer
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:        stream,
		StreamName:      "octoba",
		Workflows:       newRecordingWorkflowCreator(),
		Attempts:        5,
		Timeout:         time.Hour,
		FetchRetryDelay: time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, stream, 1)
	subscription := stream.subscription(consumer)
	if subscription == nil {
		t.Fatal("consumer was not subscribed")
	}

	transient := []error{nats.ErrNoResponders, nats.ErrConnectionClosed, nats.ErrConsumerLeadershipChanged}
	callsBefore := subscription.fetchCallCount()
	for _, err := range transient {
		subscription.failNext(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for subscription.fetchErrorCount() < len(transient) {
		if time.Now().After(deadline) {
			t.Fatalf("transient fetch errors = %d, want %d", subscription.fetchErrorCount(), len(transient))
		}
		time.Sleep(time.Millisecond)
	}
	for subscription.fetchCallCount() <= callsBefore+len(transient) {
		if time.Now().After(deadline) {
			t.Fatal("dispatch loop did not fetch again after transient errors")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-loop.done:
		t.Fatal("dispatch loop stopped after transient fetch errors")
	default:
	}
	waitForDispatchLoopCount(t, service, 1)
}

func TestDispatchServiceStopsDuringFetchRetryBackoffWhenCanceled(t *testing.T) {
	cfg := testConfig()
	consumer := ConsumerName(cfg)
	cfg.Status.Consumer = consumer
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:        stream,
		StreamName:      "octoba",
		Workflows:       newRecordingWorkflowCreator(),
		Attempts:        5,
		Timeout:         time.Hour,
		FetchRetryDelay: time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, stream, 1)
	subscription := stream.subscription(consumer)
	if subscription == nil {
		t.Fatal("consumer was not subscribed")
	}

	subscription.failNext(nats.ErrNoResponders)
	deadline := time.Now().Add(5 * time.Second)
	for subscription.fetchErrorCount() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("fetch error was not returned")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case <-loop.done:
	case <-time.After(time.Second):
		t.Fatal("dispatch loop did not stop during fetch retry backoff after cancellation")
	}
	waitForDispatchLoopCount(t, service, 0)
}

func TestFetchRetryDelayIsBounded(t *testing.T) {
	service := &DispatchService{}
	if got := service.fetchRetryDelay(); got != defaultFetchRetryDelay {
		t.Errorf("default fetch retry delay = %s, want %s", got, defaultFetchRetryDelay)
	}
	if got := (&DispatchService{FetchRetryDelay: time.Hour}).fetchRetryDelay(); got != maxFetchRetryDelay {
		t.Errorf("clamped fetch retry delay = %s, want %s", got, maxFetchRetryDelay)
	}
	delay := defaultFetchRetryDelay
	for step := 0; step < 20; step++ {
		delay = nextFetchRetryDelay(delay)
		if delay <= 0 || delay > maxFetchRetryDelay {
			t.Fatalf("next fetch retry delay = %s, want at most %s", delay, maxFetchRetryDelay)
		}
	}
}

func TestDispatchServiceStopsWhenConfigIsDeleted(t *testing.T) {
	cfg := testConfig()
	consumer := ConsumerName(cfg)
	cfg.Status.Consumer = consumer
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
	subscription := stream.subscription(consumer)

	cfg.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	service.Sync(ctx, cfg)

	waitForDispatchLoopDone(t, loop)
	waitForDispatchLoopCount(t, service, 0)
	if subscription != nil && !subscription.isUnsubscribed() {
		t.Error("subscription was not unsubscribed after the config was deleted")
	}
}

func TestControllerStopsDispatchWhenConfigLeavesCluster(t *testing.T) {
	cfg := testConfig()
	consumer := ConsumerName(cfg)
	cfg.Status.Consumer = consumer
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))

	controller := &Controller{}
	controller.applyConfigEvent(ctx, testCluster(), configEvent{config: cfg, deleted: true}, nil, service)

	waitForDispatchLoopDone(t, loop)
	waitForDispatchLoopCount(t, service, 0)
}

func TestDispatchServiceReloadUpdatesLimits(t *testing.T) {
	deadLetters := &dispatcher.NATSDeadLetterPublisher{PayloadLimit: 1 << 20}
	service := &DispatchService{
		StreamName:  "before",
		Attempts:    5,
		Timeout:     time.Hour,
		DeadLetters: deadLetters,
	}
	cluster := testCluster()
	cluster.NATS.Stream = "after"
	cluster.Limits = apply.LimitsConfig{
		NATSPayload:      "2M",
		DispatchAttempts: 9,
		DispatchTimeout:  "30m",
		WorkflowTTL:      "48h",
	}

	service.Reload(cluster)

	if service.StreamName != "after" {
		t.Errorf("stream name = %q, want after", service.StreamName)
	}
	if service.Attempts != 9 {
		t.Errorf("dispatch attempts = %d, want 9", service.Attempts)
	}
	if service.Timeout != 30*time.Minute {
		t.Errorf("dispatch timeout = %s, want 30m", service.Timeout)
	}
	if deadLetters.PayloadLimit != 2_000_000 {
		t.Errorf("dead-letter payload limit = %d, want 2000000", deadLetters.PayloadLimit)
	}
}

func TestDispatchServiceReloadLogsInvalidDispatchTimeout(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		initial time.Duration
		want    time.Duration
	}{
		{name: "malformed keeps previous", value: "soon", initial: time.Hour, want: time.Hour},
		{name: "zero keeps previous", value: "0s", initial: 30 * time.Minute, want: 30 * time.Minute},
		{name: "missing without previous uses default", value: "", initial: 0, want: time.Hour},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &logRecorder{}
			service := &DispatchService{
				Timeout: tt.initial,
				Logger:  log.New(logs, "", 0),
			}
			cluster := testCluster()
			cluster.Limits.DispatchTimeout = tt.value

			service.Reload(cluster)

			if service.Timeout != tt.want {
				t.Errorf("dispatch timeout = %s, want %s", service.Timeout, tt.want)
			}
			if count := logs.count("invalid limits.dispatchTimeout"); count != 1 {
				t.Errorf("invalid dispatch timeout log count = %d, want 1", count)
			}
		})
	}
}

func TestDispatchServiceRestartsWhenConsumerChanges(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Consumer = "octoba-first"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	first := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, stream, 1)

	cfg.Status.Consumer = "octoba-second"
	service.Sync(ctx, cfg)
	waitForDispatchLoopDone(t, first)
	second := waitForDispatchLoop(t, service, dispatchKey(cfg))
	if second == first {
		t.Error("dispatch did not restart after the consumer changed")
	}
	waitForLifecycleSubscriptions(t, stream, 2)
	if got := stream.lastConsumer(); got != "octoba-second" {
		t.Errorf("subscribed consumer = %q, want octoba-second", got)
	}
}

func TestDispatchServiceWaitsForPreviousLoopBeforeRestart(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Consumer = "octoba-first"
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	gate := make(chan struct{})
	stream.unsubscribeGate = gate
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	defer service.StopAll()
	waitForLifecycleSubscriptions(t, stream, 1)
	first := stream.subscription("octoba-first")
	if first == nil {
		t.Fatal("first consumer was not subscribed")
	}

	cfg.Status.Consumer = "octoba-second"
	done := make(chan struct{})
	go func() {
		service.Sync(ctx, cfg)
		close(done)
	}()

	select {
	case <-first.unsubscribeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("previous loop did not start unsubscribing")
	}
	select {
	case <-done:
		t.Fatal("Sync returned before the previous loop stopped")
	case <-time.After(20 * time.Millisecond):
	}
	if got := stream.subscriptionCount(); got != 1 {
		t.Fatalf("subscriptions = %d before the previous loop stopped, want 1", got)
	}
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Sync did not finish after the previous loop stopped")
	}
	waitForLifecycleSubscriptions(t, stream, 2)
	if got := stream.lastConsumer(); got != "octoba-second" {
		t.Errorf("subscribed consumer = %q, want octoba-second", got)
	}
}

func TestDispatchServiceStopAllWaitsForLoops(t *testing.T) {
	cfg := testConfig()
	cfg.Status.Consumer = ConsumerName(cfg)
	cfg.Status.Patterns = subjects.Sequences{
		"orders-created": {"orders.created": 10},
		"orders-manual":  {"orders.manual": 10},
	}
	stream := newLifecycleMessageStream()
	gate := make(chan struct{})
	stream.unsubscribeGate = gate
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release()
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, stream, 1)
	subscription := stream.subscription(ConsumerName(cfg))
	if subscription == nil {
		t.Fatal("consumer was not subscribed")
	}

	stopped := make(chan struct{})
	go func() {
		service.StopAll()
		close(stopped)
	}()

	select {
	case <-subscription.unsubscribeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("loop did not start unsubscribing")
	}
	select {
	case <-stopped:
		t.Fatal("StopAll returned before the loop stopped")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("StopAll did not finish after the loop stopped")
	}
	waitForDispatchLoopDone(t, loop)
}

func TestReconcileReplacingConsumerStopsDispatch(t *testing.T) {
	cfg := testConfig()
	cfg.Status = matchingConsumerStatus(cfg, "2026-12-02T12:00:00Z", 100)
	consumerStream := testConsumerStream(149, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{
		Name: name,
		Config: nats.ConsumerConfig{
			Durable:        name,
			FilterSubjects: []string{"orders.created", "orders.manual"},
			OptStartSeq:    100,
		},
		AckFloor: nats.SequenceInfo{Stream: 200},
	}
	reconciler, _, _ := testConsumerReconciler(cfg, consumerStream, consumers)
	messageStream := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   messageStream,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	reconciler.Dispatch = service

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Sync(ctx, cfg)
	loop := waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, messageStream, 1)

	cfg.Spec.Triggers[0].Subjects = []string{"orders.updated"}
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	waitForDispatchLoopDone(t, loop)
	waitForDispatchLoopCount(t, service, 0)
	if got := consumers.count("delete " + name); got != 1 {
		t.Errorf("consumer deletes = %d, want the consumer replaced", got)
	}
}

func TestControllerRunStopsDispatchOnDisconnectAndResumesOnReconnect(t *testing.T) {
	server := startControllerNATS(t)
	conn, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)
	jetstream, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	if _, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.created", "orders.manual"},
	}); err != nil {
		t.Fatalf("add stream: %v", err)
	}

	cfg := testConfig()
	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, cfg),
	)
	stream := &natsStream{conn: conn, jetstream: jetstream}
	workflows := newRecordingWorkflowCreator()
	connection := make(chan connectionEvent, 2)
	service := &DispatchService{
		Messages:   stream,
		StreamName: "octoba",
		Workflows:  workflows,
		Attempts:   5,
		Timeout:    time.Hour,
		Logger:     log.New(io.Discard, "", 0),
	}
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream:       &natsStreamClient{natsStream: stream},
		Consumers:    stream,
		Messages:     stream,
		Workflows:    workflows,
		Dispatch:     service,
		Connection:   connection,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()

	first := waitForDispatchLoop(t, service, dispatchKey(cfg))
	connection <- connectionEvent{}
	waitForDispatchLoopDone(t, first)
	waitForDispatchLoopCount(t, service, 0)

	connection <- connectionEvent{connected: true}
	second := waitForDispatchLoop(t, service, dispatchKey(cfg))
	if second == first {
		t.Error("dispatch did not resume after the NATS connection reconnected")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func TestControllerLogsNATSDisconnectAndReconnect(t *testing.T) {
	server := startControllerNATSPort(t, -1)
	port := server.Addr().(*net.TCPAddr).Port
	secret := &corev1.Secret{Data: map[string][]byte{
		"username": []byte("octoba"),
		"password": []byte("secret"),
	}}
	conn, _, err := bootstrap.ConnectJetStreamWhenReady(
		context.Background(),
		bootstrap.Connection{URL: server.ClientURL(), Secret: "nats", Auth: bootstrap.AuthBasic},
		secret,
		"octoba-controller",
		nil,
		nats.ReconnectWait(time.Millisecond),
		nats.ReconnectJitter(time.Millisecond, time.Millisecond),
	)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	logs := &logRecorder{}
	controller := &Controller{Logger: log.New(logs, "", 0)}
	connection := make(chan connectionEvent, 2)
	controller.watchConnection(conn, connection, nil)

	server.Shutdown()
	waitForControllerConnection(t, conn, false)
	waitForLogCount(t, logs, "controller: NATS disconnected", 1)
	waitForConnectionEvent(t, connection, false)

	server = startControllerNATSPort(t, port)
	waitForControllerConnection(t, conn, true)
	waitForLogCount(t, logs, "controller: NATS reconnected", 1)
	waitForConnectionEvent(t, connection, true)

	if got := logs.count("NATS disconnected"); got != 1 {
		t.Errorf("disconnect log lines = %d, want one", got)
	}
	if got := logs.count("NATS reconnected"); got != 1 {
		t.Errorf("reconnect log lines = %d, want one", got)
	}
	if got := logs.count("controller: NATS disconnected: "); got != 1 {
		t.Errorf("disconnect log does not name the reason: %d lines", got)
	}
	if got := logs.count("controller: NATS reconnected to " + conn.ConnectedUrl()); got != 1 {
		t.Errorf("reconnect log does not name the server: %d lines", got)
	}

	conn.Close()
	time.Sleep(20 * time.Millisecond)
	if got := logs.count("NATS disconnected"); got != 1 {
		t.Errorf("closing the client logged a disconnect: %d lines", got)
	}
}

func waitForControllerConnection(t *testing.T, conn *nats.Conn, connected bool) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for conn.IsConnected() != connected {
		if time.Now().After(deadline) {
			t.Fatalf("connection connected = %t, want %t", conn.IsConnected(), connected)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForConnectionEvent(t *testing.T, events <-chan connectionEvent, connected bool) {
	t.Helper()

	select {
	case event := <-events:
		if event.connected != connected {
			t.Fatalf("connection event connected = %t, want %t", event.connected, connected)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("connection event connected = %t was not sent", connected)
	}
}

func waitForDispatchLoop(t *testing.T, service *DispatchService, key string) *dispatchLoop {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		service.mu.Lock()
		loop := service.loops[key]
		service.mu.Unlock()
		if loop != nil {
			return loop
		}
		if time.Now().After(deadline) {
			t.Fatalf("dispatch loop for %q did not start", key)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForDispatchLoopDone(t *testing.T, loop *dispatchLoop) {
	t.Helper()
	select {
	case <-loop.done:
	case <-time.After(5 * time.Second):
		t.Fatal("dispatch loop did not stop")
	}
}

func waitForDispatchLoopCount(t *testing.T, service *DispatchService, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		service.mu.Lock()
		count := len(service.loops)
		service.mu.Unlock()
		if count == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("dispatch loops = %d, want %d", count, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForLifecycleSubscriptions(t *testing.T, stream *lifecycleMessageStream, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if count := stream.subscriptionCount(); count >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("subscriptions = %d, want %d", stream.subscriptionCount(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

type lifecycleMessageStream struct {
	mu              sync.Mutex
	subscriptions   []*lifecycleSubscription
	unsubscribeGate <-chan struct{}
}

func newLifecycleMessageStream() *lifecycleMessageStream {
	return &lifecycleMessageStream{}
}

func (s *lifecycleMessageStream) PullSubscribe(
	_, durable string,
	_ ...nats.SubOpt,
) (dispatcher.PullSubscription, error) {
	subscription := &lifecycleSubscription{
		consumer:           durable,
		messages:           make(chan *nats.Msg, 1),
		closed:             make(chan struct{}),
		fetchTimeout:       2 * time.Millisecond,
		unsubscribeStarted: make(chan struct{}),
		unsubscribeGate:    s.unsubscribeGate,
	}
	s.mu.Lock()
	s.subscriptions = append(s.subscriptions, subscription)
	s.mu.Unlock()
	return subscription, nil
}

func (s *lifecycleMessageStream) subscription(consumer string) *lifecycleSubscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := len(s.subscriptions) - 1; index >= 0; index-- {
		if s.subscriptions[index].consumer == consumer {
			return s.subscriptions[index]
		}
	}
	return nil
}

func (s *lifecycleMessageStream) subscriptionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subscriptions)
}

func (s *lifecycleMessageStream) lastConsumer() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subscriptions) == 0 {
		return ""
	}
	return s.subscriptions[len(s.subscriptions)-1].consumer
}

func (s *lifecycleMessageStream) fail(consumer string, err error) {
	if subscription := s.subscription(consumer); subscription != nil {
		subscription.fail(err)
	}
}

type lifecycleSubscription struct {
	consumer               string
	fetchTimeout           time.Duration
	messages               chan *nats.Msg
	closed                 chan struct{}
	closeOnce              sync.Once
	unsubscribeStarted     chan struct{}
	unsubscribeStartedOnce sync.Once
	unsubscribeGate        <-chan struct{}
	mu                     sync.Mutex
	fetchErr               error
	fetchErrs              []error
	fetchCalls             int
	fetchErrors            int
	unsubscribed           bool
}

func (s *lifecycleSubscription) Fetch(int, ...nats.PullOpt) ([]*nats.Msg, error) {
	s.mu.Lock()
	s.fetchCalls++
	if len(s.fetchErrs) > 0 {
		err := s.fetchErrs[0]
		s.fetchErrs = s.fetchErrs[1:]
		s.fetchErrors++
		s.mu.Unlock()
		return nil, err
	}
	err := s.fetchErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	select {
	case <-s.closed:
		s.mu.Lock()
		err := s.fetchErr
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, nats.ErrBadSubscription
	case message := <-s.messages:
		return []*nats.Msg{message}, nil
	case <-time.After(s.fetchTimeout):
		return nil, nats.ErrTimeout
	}
}

func (s *lifecycleSubscription) failNext(err error) {
	s.mu.Lock()
	s.fetchErrs = append(s.fetchErrs, err)
	s.mu.Unlock()
}

func (s *lifecycleSubscription) fetchCallCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetchCalls
}

func (s *lifecycleSubscription) fetchErrorCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetchErrors
}

func (s *lifecycleSubscription) Unsubscribe() error {
	if s.unsubscribeStarted != nil {
		s.unsubscribeStartedOnce.Do(func() { close(s.unsubscribeStarted) })
	}
	if s.unsubscribeGate != nil {
		<-s.unsubscribeGate
	}
	s.closeOnce.Do(func() { close(s.closed) })
	s.mu.Lock()
	s.unsubscribed = true
	s.mu.Unlock()
	return nil
}

func (s *lifecycleSubscription) fail(err error) {
	s.mu.Lock()
	s.fetchErr = err
	s.mu.Unlock()
	s.closeOnce.Do(func() { close(s.closed) })
}

func (s *lifecycleSubscription) isUnsubscribed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unsubscribed
}
