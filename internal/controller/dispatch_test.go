package controller

import (
	"context"
	"fmt"
	"io"
	"log"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
	"github.com/zon/octoba/internal/subjects"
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
	cfg.Spec.Workflows = append(
		cfg.Spec.Workflows,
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
		t.Errorf("created workflows = %v, want orders-any and orders-created", workflows.workflows)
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
	cfg.Spec.Workflows = append(
		cfg.Spec.Workflows,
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
	cfg.Spec.Workflows = []apply.OctobaWorkflow{{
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
	if len(workflows.workflows) != 0 {
		t.Errorf("created %d Workflows, want none", len(workflows.workflows))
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
	if len(result.Matched) != 0 || len(workflows.workflows) != 0 {
		t.Errorf("result = %+v with %d Workflows, want no match", result, len(workflows.workflows))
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
	if len(workflows.workflows) != 0 {
		t.Errorf("created %d Workflows for a non-matching message, want none", len(workflows.workflows))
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

	server, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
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
	workflows map[string]dispatcher.Workflow
}

func newRecordingWorkflowCreator() *recordingWorkflowCreator {
	return &recordingWorkflowCreator{workflows: make(map[string]dispatcher.Workflow)}
}

func (c *recordingWorkflowCreator) CreateWorkflow(_ context.Context, workflow dispatcher.Workflow) error {
	c.workflows[workflow.Template] = workflow
	return nil
}

func (c *recordingWorkflowCreator) WorkflowExists(_ context.Context, name, namespace string) (bool, error) {
	for _, workflow := range c.workflows {
		if workflow.Name == name && workflow.Namespace == namespace {
			return true, nil
		}
	}
	return false, nil
}

func (c *recordingWorkflowCreator) has(template string) bool {
	_, ok := c.workflows[template]
	return ok
}

func (c *recordingWorkflowCreator) workflow(template string) dispatcher.Workflow {
	return c.workflows[template]
}
