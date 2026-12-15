//go:build integration

package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

var (
	dispatcherIntegrationClient  kubernetes.Interface
	dispatcherIntegrationDynamic dynamic.Interface
	dispatcherIntegrationNATS    *natsserver.Server
	dispatcherIntegrationURL     string
	dispatcherIntegrationNames   atomic.Uint64
)

func TestMain(m *testing.M) {
	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("testdata", "crds")},
		ErrorIfCRDPathMissing: true,
	}
	config, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start envtest: %v\nSet KUBEBUILDER_ASSETS to the envtest binaries.\n", err)
		os.Exit(1)
	}

	dispatcherIntegrationClient, err = kubernetes.NewForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create Kubernetes client: %v\n", err)
		_ = testEnv.Stop()
		os.Exit(1)
	}
	dispatcherIntegrationDynamic, err = dynamic.NewForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create dynamic Kubernetes client: %v\n", err)
		_ = testEnv.Stop()
		os.Exit(1)
	}

	storeDir, err := os.MkdirTemp("", "octoba-dispatcher-nats-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create NATS store directory: %v\n", err)
		_ = testEnv.Stop()
		os.Exit(1)
	}
	dispatcherIntegrationNATS, dispatcherIntegrationURL, err = startDispatcherIntegrationNATS(storeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start NATS server: %v\n", err)
		_ = testEnv.Stop()
		_ = os.RemoveAll(storeDir)
		os.Exit(1)
	}

	code := m.Run()

	dispatcherIntegrationNATS.Shutdown()
	_ = os.RemoveAll(storeDir)
	if err := testEnv.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop envtest: %v\n", err)
	}
	os.Exit(code)
}

func TestDispatcherIntegrationCreatesWorkflowAndState(t *testing.T) {
	env := newDispatcherIntegrationEnv(t)
	env.start(t)
	defer env.stop(t)

	env.waitForConsumer(t, "orders.created")
	env.waitForState(t, map[string]map[string]uint64{
		"orders-created": {"orders.created": 1},
	}, 1)

	ack := env.publish(t, "orders.created", []byte(`{"id":"1"}`))
	name := env.workflowName("orders-created", ack.Sequence)
	env.waitForWorkflow(t, name)
	assertDispatcherIntegrationWorkflow(t, env.getWorkflow(t, name), env, "orders-created", ack.Sequence, "orders.created")
	env.assertState(t, map[string]map[string]uint64{
		"orders-created": {"orders.created": 1},
	}, 1)
}

func TestDispatcherIntegrationReplacesConsumer(t *testing.T) {
	env := newDispatcherIntegrationEnv(t)
	env.start(t)
	defer env.stop(t)

	env.waitForConsumer(t, "orders.created")
	before := env.consumerInfo(t)
	env.updateConfig(t, env.configData("orders.shipped", 1))

	env.waitForConsumer(t, "orders.shipped")
	after := env.consumerInfo(t)
	if !before.Created.IsZero() && !after.Created.IsZero() && !after.Created.After(before.Created) {
		t.Errorf("consumer creation time = %s, want after the original %s", after.Created, before.Created)
	}
	env.waitForState(t, map[string]map[string]uint64{
		"orders-created": {"orders.shipped": 1},
	}, 1)

	ack := env.publish(t, "orders.shipped", []byte(`{"id":"2"}`))
	name := env.workflowName("orders-created", ack.Sequence)
	env.waitForWorkflow(t, name)
	assertDispatcherIntegrationWorkflow(t, env.getWorkflow(t, name), env, "orders-created", ack.Sequence, "orders.shipped")
}

func TestDispatcherIntegrationRestartAttachesWithoutReplay(t *testing.T) {
	env := newDispatcherIntegrationEnv(t)
	env.start(t)

	env.waitForConsumer(t, "orders.created")
	ack := env.publish(t, "orders.created", []byte(`{"id":"1"}`))
	name := env.workflowName("orders-created", ack.Sequence)
	env.waitForWorkflow(t, name)
	env.waitForAck(t, ack.Sequence)

	before := env.consumerInfo(t)
	beforeState := env.stateConfigMap(t)
	env.stop(t)

	if err := dispatcherIntegrationDynamic.Resource(WorkflowResource).
		Namespace(env.workflowNamespace).
		Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete Workflow %q: %v", name, err)
	}

	env.reconciler = env.newReconciler()
	env.start(t)
	defer env.stop(t)

	env.waitForAttachedConsumer(t, before.Created)
	env.waitForStateResourceVersion(t, beforeState.ResourceVersion)

	// Let a periodic reconcile pass so an acknowledged message that was
	// replayed would recreate the deleted Workflow.
	time.Sleep(1500 * time.Millisecond)
	if _, err := env.getExistingWorkflow(name); !apierrors.IsNotFound(err) {
		t.Fatalf("Workflow %q after restart error = %v, want it not to be replayed", name, err)
	}

	second := env.publish(t, "orders.created", []byte(`{"id":"2"}`))
	secondName := env.workflowName("orders-created", second.Sequence)
	env.waitForWorkflow(t, secondName)
	assertDispatcherIntegrationWorkflow(t, env.getWorkflow(t, secondName), env, "orders-created", second.Sequence, "orders.created")
}

func TestDispatcherIntegrationDeletesConsumerAndState(t *testing.T) {
	env := newDispatcherIntegrationEnv(t)
	env.start(t)
	defer env.stop(t)

	env.waitForConsumer(t, "orders.created")
	env.waitForState(t, map[string]map[string]uint64{
		"orders-created": {"orders.created": 1},
	}, 1)

	if err := dispatcherIntegrationClient.CoreV1().ConfigMaps(env.namespace).
		Delete(context.Background(), env.configMap.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete dispatcher ConfigMap %q: %v", env.configMap.Name, err)
	}

	env.waitForConsumerMissing(t)
	env.waitForStateMissing(t)
}

type dispatcherIntegrationEnv struct {
	namespace         string
	workflowNamespace string
	identifier        string
	stream            string
	epoch             string
	configMap         *corev1.ConfigMap
	consumer          string
	state             string
	conn              *nats.Conn
	js                nats.JetStreamContext
	reconciler        *Reconciler
	cancel            context.CancelFunc
	done              chan error
}

func newDispatcherIntegrationEnv(t *testing.T) *dispatcherIntegrationEnv {
	t.Helper()

	namespace := dispatcherIntegrationName("namespace")
	createDispatcherIntegrationNamespace(t, namespace)
	workflowNamespace := dispatcherIntegrationName("workflows")
	createDispatcherIntegrationNamespace(t, workflowNamespace)

	conn, err := nats.Connect(dispatcherIntegrationURL)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(conn.Close)

	js, err := conn.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	stream := dispatcherIntegrationName("stream")
	info, err := js.AddStream(&nats.StreamConfig{
		Name:     stream,
		Subjects: []string{"orders.>"},
	})
	if err != nil {
		t.Fatalf("add stream %q: %v", stream, err)
	}
	t.Cleanup(func() {
		_ = js.DeleteStream(stream)
	})

	env := &dispatcherIntegrationEnv{
		namespace:         namespace,
		workflowNamespace: workflowNamespace,
		identifier:        dispatcherIntegrationName("repo"),
		stream:            stream,
		epoch:             info.Created.UTC().Format(time.RFC3339),
		conn:              conn,
		js:                js,
	}
	env.configMap = createDispatcherIntegrationConfigMap(t, env, env.configData("orders.created", 1))

	env.consumer, err = ConsumerName(env.configMap)
	if err != nil {
		t.Fatalf("ConsumerName() error = %v", err)
	}
	env.state, err = StateConfigMapName(env.configMap)
	if err != nil {
		t.Fatalf("StateConfigMapName() error = %v", err)
	}
	env.reconciler = env.newReconciler()
	return env
}

func (e *dispatcherIntegrationEnv) newReconciler() *Reconciler {
	kube := NewKubernetesClient(dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace), e.namespace)
	stream := jetStream{context: e.js}
	return &Reconciler{
		Kubernetes: kube,
		States:     kube,
		Stream:     stream,
		Workflows:  NewWorkflowClient(dispatcherIntegrationDynamic),
		DeadLetters: &NATSDeadLetterPublisher{
			Publisher:    stream,
			PayloadLimit: e.conn.MaxPayload(),
		},
		Clock:          SystemClock{},
		Namespace:      e.namespace,
		StreamName:     e.stream,
		Settings:       Settings{DispatchAttempts: 5, DispatchTimeout: time.Minute, WorkflowTTL: time.Hour},
		ResyncPeriod:   time.Second,
		ReconnectDelay: 100 * time.Millisecond,
		Logger:         log.New(io.Discard, "", 0),
	}
}

func (e *dispatcherIntegrationEnv) configData(pattern string, activation uint64) string {
	return fmt.Sprintf(`epoch: %q
workflows:
  orders-created:
    namespace: %s
    patterns:
      %s: %d
`, e.epoch, e.workflowNamespace, pattern, activation)
}

func (e *dispatcherIntegrationEnv) start(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- e.reconciler.Run(ctx)
	}()
	e.cancel = cancel
	e.done = done
}

func (e *dispatcherIntegrationEnv) stop(t *testing.T) {
	t.Helper()

	if e.cancel == nil {
		return
	}
	e.cancel()
	e.reconciler.stopDispatch()
	select {
	case err := <-e.done:
		if err != nil {
			t.Errorf("dispatcher Run() error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("dispatcher did not stop")
	}
	e.cancel = nil
	e.done = nil
}

func (e *dispatcherIntegrationEnv) updateConfig(t *testing.T, data string) {
	t.Helper()

	current, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
		Get(context.Background(), e.configMap.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", e.configMap.Name, err)
	}
	current.Data[DispatcherConfigMapKey] = data
	updated, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
		Update(context.Background(), current, metav1.UpdateOptions{})
	if err != nil {
		t.Fatalf("update dispatcher ConfigMap %q: %v", e.configMap.Name, err)
	}
	e.configMap = updated
}

func (e *dispatcherIntegrationEnv) publish(t *testing.T, subject string, data []byte) *nats.PubAck {
	t.Helper()

	ack, err := e.js.Publish(subject, data)
	if err != nil {
		t.Fatalf("publish to %q: %v", subject, err)
	}
	return ack
}

func (e *dispatcherIntegrationEnv) workflowName(workflow string, sequence uint64) string {
	return WorkflowName(workflow, e.stream, e.epoch, sequence)
}

func (e *dispatcherIntegrationEnv) consumerInfo(t *testing.T) *nats.ConsumerInfo {
	t.Helper()

	info, err := e.js.ConsumerInfo(e.stream, e.consumer)
	if err != nil {
		t.Fatalf("get consumer %q: %v", e.consumer, err)
	}
	return info
}

func (e *dispatcherIntegrationEnv) stateConfigMap(t *testing.T) *corev1.ConfigMap {
	t.Helper()

	configMap, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
		Get(context.Background(), e.state, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get state ConfigMap %q: %v", e.state, err)
	}
	return configMap
}

func (e *dispatcherIntegrationEnv) getExistingWorkflow(name string) (*unstructured.Unstructured, error) {
	return dispatcherIntegrationDynamic.Resource(WorkflowResource).
		Namespace(e.workflowNamespace).
		Get(context.Background(), name, metav1.GetOptions{})
}

func (e *dispatcherIntegrationEnv) getWorkflow(t *testing.T, name string) *unstructured.Unstructured {
	t.Helper()

	workflow, err := e.getExistingWorkflow(name)
	if err != nil {
		t.Fatalf("get Workflow %q: %v", name, err)
	}
	return workflow
}

func (e *dispatcherIntegrationEnv) waitForConsumer(t *testing.T, filter string) {
	t.Helper()

	waitForDispatcherIntegration(t, "consumer "+e.consumer+" with filter "+filter, func() error {
		info, err := e.js.ConsumerInfo(e.stream, e.consumer)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(info.Config.FilterSubjects, []string{filter}) {
			return fmt.Errorf("filters = %v, want [%s]", info.Config.FilterSubjects, filter)
		}
		return nil
	})
}

func (e *dispatcherIntegrationEnv) waitForAttachedConsumer(t *testing.T, created time.Time) {
	t.Helper()

	waitForDispatcherIntegration(t, "consumer "+e.consumer+" attached at its saved position", func() error {
		info, err := e.js.ConsumerInfo(e.stream, e.consumer)
		if err != nil {
			return err
		}
		if !info.Created.Equal(created) {
			return fmt.Errorf("creation time = %s, want %s", info.Created, created)
		}
		return nil
	})
}

func (e *dispatcherIntegrationEnv) waitForConsumerMissing(t *testing.T) {
	t.Helper()

	waitForDispatcherIntegration(t, "consumer "+e.consumer+" deleted", func() error {
		_, err := e.js.ConsumerInfo(e.stream, e.consumer)
		if errors.Is(err, nats.ErrConsumerNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("consumer still exists")
	})
}

func (e *dispatcherIntegrationEnv) waitForAck(t *testing.T, sequence uint64) {
	t.Helper()

	waitForDispatcherIntegration(t, fmt.Sprintf("sequence %d acknowledged", sequence), func() error {
		info, err := e.js.ConsumerInfo(e.stream, e.consumer)
		if err != nil {
			return err
		}
		if info.AckFloor.Stream < sequence {
			return fmt.Errorf("ack floor = %d, want at least %d", info.AckFloor.Stream, sequence)
		}
		return nil
	})
}

func (e *dispatcherIntegrationEnv) waitForWorkflow(t *testing.T, name string) {
	t.Helper()

	waitForDispatcherIntegration(t, "Workflow "+name, func() error {
		_, err := e.getExistingWorkflow(name)
		return err
	})
}

func (e *dispatcherIntegrationEnv) waitForState(t *testing.T, workflows map[string]map[string]uint64, resume uint64) {
	t.Helper()

	waitForDispatcherIntegration(t, "state ConfigMap "+e.state, func() error {
		configMap, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
			Get(context.Background(), e.state, metav1.GetOptions{})
		if err != nil {
			return err
		}
		state, err := ReadStateConfigMap(configMap)
		if err != nil {
			return err
		}
		if state.Epoch != e.epoch {
			return fmt.Errorf("epoch = %q, want %q", state.Epoch, e.epoch)
		}
		if state.Resume != resume {
			return fmt.Errorf("resume = %d, want %d", state.Resume, resume)
		}
		if !reflect.DeepEqual(map[string]map[string]uint64(state.Workflows), workflows) {
			return fmt.Errorf("workflows = %v, want %v", state.Workflows, workflows)
		}
		return nil
	})
}

func (e *dispatcherIntegrationEnv) waitForStateResourceVersion(t *testing.T, resourceVersion string) {
	t.Helper()

	waitForDispatcherIntegration(t, "state ConfigMap "+e.state+" unchanged", func() error {
		configMap, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
			Get(context.Background(), e.state, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if configMap.ResourceVersion != resourceVersion {
			return fmt.Errorf("resource version = %q, want %q", configMap.ResourceVersion, resourceVersion)
		}
		return nil
	})
}

func (e *dispatcherIntegrationEnv) waitForStateMissing(t *testing.T) {
	t.Helper()

	waitForDispatcherIntegration(t, "state ConfigMap "+e.state+" deleted", func() error {
		_, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(e.namespace).
			Get(context.Background(), e.state, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("state ConfigMap still exists")
	})
}

func (e *dispatcherIntegrationEnv) assertState(t *testing.T, workflows map[string]map[string]uint64, resume uint64) {
	t.Helper()

	state, err := ReadStateConfigMap(e.stateConfigMap(t))
	if err != nil {
		t.Fatalf("ReadStateConfigMap() error = %v", err)
	}
	if state.Epoch != e.epoch {
		t.Errorf("state epoch = %q, want %q", state.Epoch, e.epoch)
	}
	if state.Resume != resume {
		t.Errorf("state resume = %d, want %d", state.Resume, resume)
	}
	if !reflect.DeepEqual(map[string]map[string]uint64(state.Workflows), workflows) {
		t.Errorf("state workflows = %v, want %v", state.Workflows, workflows)
	}
}

func assertDispatcherIntegrationWorkflow(
	t *testing.T,
	workflow *unstructured.Unstructured,
	env *dispatcherIntegrationEnv,
	name string,
	sequence uint64,
	subject string,
) {
	t.Helper()

	if got := workflow.GetAPIVersion(); got != WorkflowAPIVersion {
		t.Errorf("Workflow apiVersion = %q, want %q", got, WorkflowAPIVersion)
	}
	if got := workflow.GetKind(); got != WorkflowKind {
		t.Errorf("Workflow kind = %q, want %q", got, WorkflowKind)
	}
	if got := workflow.GetNamespace(); got != env.workflowNamespace {
		t.Errorf("Workflow namespace = %q, want %q", got, env.workflowNamespace)
	}
	template, _, err := unstructured.NestedString(workflow.Object, "spec", "workflowTemplateRef", "name")
	if err != nil {
		t.Fatalf("read Workflow template: %v", err)
	}
	if template != name {
		t.Errorf("Workflow template = %q, want %q", template, name)
	}

	raw, _, err := unstructured.NestedSlice(workflow.Object, "spec", "arguments", "parameters")
	if err != nil {
		t.Fatalf("read Workflow parameters: %v", err)
	}
	parameters := make(map[string]string, len(raw))
	for _, item := range raw {
		parameter, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("Workflow parameter = %#v, want a mapping", item)
		}
		value, _, err := unstructured.NestedString(parameter, "name")
		if err != nil {
			t.Fatalf("read Workflow parameter name: %v", err)
		}
		parameterValue, _, err := unstructured.NestedString(parameter, "value")
		if err != nil {
			t.Fatalf("read Workflow parameter value: %v", err)
		}
		parameters[value] = parameterValue
	}

	want := workflowParameters(env.stream, env.epoch, Message{Subject: subject, Sequence: sequence}, name, env.workflowNamespace)
	if !reflect.DeepEqual(parameters, want) {
		t.Errorf("Workflow parameters = %v, want %v", parameters, want)
	}
}

func startDispatcherIntegrationNATS(storeDir string) (*natsserver.Server, string, error) {
	options := &natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  storeDir,
		NoLog:     true,
		NoSigs:    true,
	}
	server, err := natsserver.NewServer(options)
	if err != nil {
		return nil, "", err
	}

	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		return nil, "", fmt.Errorf("server did not become ready")
	}
	return server, server.ClientURL(), nil
}

func createDispatcherIntegrationNamespace(t *testing.T, name string) {
	t.Helper()

	_, err := dispatcherIntegrationClient.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create namespace %q: %v", name, err)
	}
	t.Cleanup(func() {
		_ = dispatcherIntegrationClient.CoreV1().Namespaces().Delete(context.Background(), name, metav1.DeleteOptions{})
	})
}

func createDispatcherIntegrationConfigMap(t *testing.T, env *dispatcherIntegrationEnv, data string) *corev1.ConfigMap {
	t.Helper()

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dispatcherIntegrationName("dispatcher"),
			Namespace: env.namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "Octoba",
				"app.kubernetes.io/part-of":    env.identifier,
				"app.kubernetes.io/instance":   "orders",
				"app.kubernetes.io/component":  DispatcherComponent,
			},
			Annotations: map[string]string{"octoba.io/repo": "github.com/zon/" + env.identifier},
		},
		Data: map[string]string{DispatcherConfigMapKey: data},
	}
	created, err := dispatcherIntegrationClient.CoreV1().ConfigMaps(env.namespace).
		Create(context.Background(), configMap, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create dispatcher ConfigMap: %v", err)
	}
	return created
}

func waitForDispatcherIntegration(t *testing.T, description string, check func() error) {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)
	var last error
	for {
		err := check()
		if err == nil {
			return
		}
		last = err
		if time.Now().After(deadline) {
			t.Fatalf("wait for %s: %v", description, last)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func dispatcherIntegrationName(prefix string) string {
	return fmt.Sprintf("it-%s-%d", prefix, dispatcherIntegrationNames.Add(1))
}
