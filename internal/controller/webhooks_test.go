package controller

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestControllerReconcileAddsWebhookSubjects(t *testing.T) {
	stream := newWebhookStream()
	client := fake.NewSimpleClientset(
		testClusterConfigMap(t),
		webhookTestConfigMap(t, "    events:\n      - push\n"),
	)
	leases := client.CoordinationV1().Leases("octoba")
	stream.checkLease = func() {
		assertControllerLeaseHeld(t, leases, apply.StreamLeaseName("octoba"), "controller-test")
	}

	controller := &Controller{
		Kubernetes:   client,
		Dynamic:      webhookTestDynamicClient(),
		Namespace:    "octoba",
		Stream:       stream,
		Leases:       leases,
		LeaseOptions: testLeaseOptions("controller-test"),
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	assertWebhookStreamSubjects(t, stream, []string{"github.zon/octoba.push"})
	assertControllerLeaseReleased(t, leases, apply.StreamLeaseName("octoba"))
}

func TestControllerReconcileKeepsExistingStreamSubjects(t *testing.T) {
	stream := newWebhookStream()
	stream.info.Config.Subjects = []string{"orders.old"}
	client := fake.NewSimpleClientset(
		testClusterConfigMap(t),
		webhookTestConfigMap(t, "    events:\n      - push\n"),
	)

	controller := &Controller{
		Kubernetes: client,
		Dynamic:    webhookTestDynamicClient(),
		Namespace:  "octoba",
		Stream:     stream,
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	assertWebhookStreamSubjects(t, stream, []string{"orders.old", "github.zon/octoba.push"})
}

func TestControllerReconcileAddsWildcardForEmptyWebhookEvents(t *testing.T) {
	stream := newWebhookStream()
	client := fake.NewSimpleClientset(
		testClusterConfigMap(t),
		webhookTestConfigMap(t, ""),
	)

	controller := &Controller{
		Kubernetes: client,
		Dynamic:    webhookTestDynamicClient(),
		Namespace:  "octoba",
		Stream:     stream,
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	assertWebhookStreamSubjects(t, stream, []string{"github.zon/octoba.>"})
}

func TestControllerReconcileIgnoresMissingWebhooksConfigMap(t *testing.T) {
	stream := newWebhookStream()
	client := fake.NewSimpleClientset(testClusterConfigMap(t))

	controller := &Controller{
		Kubernetes: client,
		Dynamic:    webhookTestDynamicClient(),
		Namespace:  "octoba",
		Stream:     stream,
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if updates := stream.UpdateCount(); updates != 0 {
		t.Errorf("stream updates = %d, want 0", updates)
	}
}

func TestControllerReconcileReportsInvalidWebhooksConfigMap(t *testing.T) {
	stream := newWebhookStream()
	configMap := webhookTestConfigMap(t, "")
	configMap.Data[webhooks.ConfigMapKey] = "repos:\n  - uri: github.com/zon/octoba\n"
	client := fake.NewSimpleClientset(testClusterConfigMap(t), configMap)

	controller := &Controller{
		Kubernetes: client,
		Dynamic:    webhookTestDynamicClient(),
		Namespace:  "octoba",
		Stream:     stream,
	}

	if err := controller.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile() error = nil, want an invalid webhooks ConfigMap")
	}
	if updates := stream.UpdateCount(); updates != 0 {
		t.Errorf("stream updates = %d, want 0", updates)
	}
}

func TestControllerRunWatchesWebhooksConfigMap(t *testing.T) {
	stream := newWebhookStream()
	configMap := webhookTestConfigMap(t, "    events:\n      - push\n")
	client := fake.NewSimpleClientset(testClusterConfigMap(t), configMap)
	controller := &Controller{
		Kubernetes:   client,
		Dynamic:      webhookTestDynamicClient(),
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream:       stream,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForWebhookStreamSubjects(t, stream, []string{"github.zon/octoba.push"})

	current, err := client.CoreV1().ConfigMaps("octoba").Get(
		context.Background(),
		configMap.Name,
		metav1.GetOptions{},
	)
	if err != nil {
		cancel()
		t.Fatalf("get webhooks ConfigMap: %v", err)
	}
	current.Data[webhooks.ConfigMapKey] = "tls:\n  secret: webhook-tls\nrepos:\n  - uri: github.com/zon/octoba\n    secret: webhook\n    events:\n      - push\n      - issues\n"
	if _, err := client.CoreV1().ConfigMaps("octoba").Update(
		context.Background(),
		current,
		metav1.UpdateOptions{},
	); err != nil {
		cancel()
		t.Fatalf("update webhooks ConfigMap: %v", err)
	}

	waitForWebhookStreamSubjects(t, stream, []string{"github.zon/octoba.push", "github.zon/octoba.issues"})

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func TestWatchConfigMapsReturnsContextErrorWhenSyncFails(t *testing.T) {
	client := fake.NewSimpleClientset()
	controller := &Controller{
		Kubernetes:   client,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := controller.watchConfigMaps(ctx, make(chan *corev1.ConfigMap, 1))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("watchConfigMaps() error = %v, want context.Canceled", err)
	}
}

func TestEnqueueConfigMapStopsWhenContextIsDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	events := make(chan *corev1.ConfigMap)
	done := make(chan struct{})
	go func() {
		enqueueConfigMap(ctx, events, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: webhooks.ConfigMapName},
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("enqueueConfigMap() did not stop after its context was cancelled")
	}
}

func webhookTestConfigMap(t *testing.T, events string) *corev1.ConfigMap {
	t.Helper()
	data := "tls:\n  secret: webhook-tls\nrepos:\n  - uri: github.com/zon/octoba\n    secret: webhook\n"
	data += events
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: webhooks.ConfigMapName, Namespace: "octoba"},
		Data:       map[string]string{webhooks.ConfigMapKey: data},
	}
}

func webhookTestDynamicClient() *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
		},
	)
}

func assertWebhookStreamSubjects(t *testing.T, stream *webhookStream, want []string) {
	t.Helper()
	got := stream.Subjects()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects = %v, want %v", got, want)
	}
}

func waitForWebhookStreamSubjects(t *testing.T, stream *webhookStream, want []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if sameWebhookSubjects(stream.Subjects(), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stream subjects = %v, want %v", stream.Subjects(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sameWebhookSubjects(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]struct{}, len(got))
	for _, subject := range got {
		seen[subject] = struct{}{}
	}
	for _, subject := range want {
		if _, ok := seen[subject]; !ok {
			return false
		}
	}
	return true
}

type webhookStream struct {
	mu         sync.Mutex
	info       nats.StreamInfo
	updates    int
	checkLease func()
}

func newWebhookStream() *webhookStream {
	return &webhookStream{
		info: nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 1},
			Config:  nats.StreamConfig{Name: "octoba"},
		},
	}
}

func (s *webhookStream) StreamInfo(string) (*nats.StreamInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copyStreamInfo(s.info), nil
}

func (s *webhookStream) UpdateStream(config *nats.StreamConfig, _ ...nats.JSOpt) (*nats.StreamInfo, error) {
	s.check()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.info.Config = *config
	s.info.Config.Subjects = append([]string(nil), config.Subjects...)
	s.updates++
	return copyStreamInfo(s.info), nil
}

func (s *webhookStream) Subjects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.info.Config.Subjects...)
}

func (s *webhookStream) UpdateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updates
}

func (s *webhookStream) check() {
	if s.checkLease != nil {
		s.checkLease()
	}
}

func copyStreamInfo(info nats.StreamInfo) *nats.StreamInfo {
	copied := info
	copied.Config.Subjects = append([]string(nil), info.Config.Subjects...)
	return &copied
}
