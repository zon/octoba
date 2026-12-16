package controller

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/webhooks"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestReconcileWritesWebhookRoute(t *testing.T) {
	cfg := webhookOnlyConfig()
	cfg.Annotations[apply.RepositoryAnnotation] = "https://GitHub.com/Zon/Orders.git/"
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{
		Subject: "github.zon/orders.pr-comment",
		Events:  []string{"Issue_Comment", "issue_comment"},
		Filters: config.Filters{
			Require: []config.Filter{{Path: "sender.login", Values: []string{"zon"}}},
			Reject:  []config.Filter{{Path: "action", Values: []string{"edited"}}},
		},
	}}
	client := fake.NewSimpleClientset()
	status := &memoryStatus{}
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), status)
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)

	routes := readRoutes(t, client, "octoba")
	want := []webhooks.Route{{
		URI: "github.com/zon/orders",
		Webhooks: []webhooks.RouteWebhook{{
			Subject: "github.zon/orders.pr-comment",
			Events:  []string{"issue_comment"},
			Filters: webhooks.Filters{
				Require: []webhooks.Filter{{Path: "sender.login", Values: []string{"zon"}}},
				Reject:  []webhooks.Filter{{Path: "action", Values: []string{"edited"}}},
			},
		}},
	}}
	if !reflect.DeepEqual(routes, want) {
		t.Errorf("routes = %#v, want %#v", routes, want)
	}
}

func TestReconcileWritesSeveralRoutes(t *testing.T) {
	first := webhookOnlyConfig()
	first.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	second := webhookOnlyConfig()
	second.Name = "github.com-zon-billing"
	second.Annotations[apply.RepositoryAnnotation] = "github.com/zon/billing"
	second.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/billing.push"}}
	client := fake.NewSimpleClientset()
	reconciler := testReconciler(&memoryStore{}, testSecrets(first), &memoryStatus{})
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"

	if err := reconciler.Reconcile(context.Background(), first); err != nil {
		t.Fatalf("Reconcile(first) error = %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), second); err != nil {
		t.Fatalf("Reconcile(second) error = %v", err)
	}

	routes := readRoutes(t, client, "octoba")
	if len(routes) != 2 {
		t.Fatalf("routes = %#v, want 2", routes)
	}
	if routes[0].URI != "github.com/zon/billing" || routes[1].URI != "github.com/zon/orders" {
		t.Errorf("route URIs = %q, %q", routes[0].URI, routes[1].URI)
	}
}

func TestReconcileReplacesWebhookRoute(t *testing.T) {
	cfg := webhookOnlyConfig()
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	client := fake.NewSimpleClientset()
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), &memoryStatus{})
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{
		Subject: "github.zon/orders.issues",
		Events:  []string{"issues"},
	}}
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}

	routes := readRoutes(t, client, "octoba")
	if len(routes) != 1 || len(routes[0].Webhooks) != 1 {
		t.Fatalf("routes = %#v, want one webhook", routes)
	}
	if got := routes[0].Webhooks[0].Subject; got != "github.zon/orders.issues" {
		t.Errorf("subject = %q, want the replacement", got)
	}
	if got := routes[0].Webhooks[0].Events; !reflect.DeepEqual(got, []string{"issues"}) {
		t.Errorf("events = %v, want [issues]", got)
	}
}

func TestReconcileRemovesRouteWhenWebhooksAreEmpty(t *testing.T) {
	first := webhookOnlyConfig()
	first.Spec.Triggers = []apply.OctobaWorkflow{{
		Name:     "orders-created",
		Subjects: []string{"orders.created"},
		Command:  []string{"run"},
	}}
	first.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	second := webhookOnlyConfig()
	second.Name = "github.com-zon-billing"
	second.Annotations[apply.RepositoryAnnotation] = "github.com/zon/billing"
	second.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/billing.push"}}
	client := fake.NewSimpleClientset()
	reconciler := testReconciler(&memoryStore{}, testSecrets(first), &memoryStatus{})
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, first); err != nil {
		t.Fatalf("Reconcile(first) error = %v", err)
	}
	if err := reconciler.Reconcile(ctx, second); err != nil {
		t.Fatalf("Reconcile(second) error = %v", err)
	}
	first.Spec.Webhooks = nil
	if err := reconciler.Reconcile(ctx, first); err != nil {
		t.Fatalf("Reconcile(first without webhooks) error = %v", err)
	}

	routes := readRoutes(t, client, "octoba")
	if len(routes) != 1 || routes[0].URI != "github.com/zon/billing" {
		t.Errorf("routes = %#v, want only the billing route", routes)
	}
}

func TestReconcileRemovesRouteWhenConfigIsDeleted(t *testing.T) {
	first := webhookOnlyConfig()
	first.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	first.Finalizers = []string{Finalizer}
	second := webhookOnlyConfig()
	second.Name = "github.com-zon-billing"
	second.Annotations[apply.RepositoryAnnotation] = "github.com/zon/billing"
	second.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/billing.push"}}
	client := fake.NewSimpleClientset()
	reconciler := testReconciler(&memoryStore{}, testSecrets(first), &memoryStatus{})
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, first); err != nil {
		t.Fatalf("Reconcile(first) error = %v", err)
	}
	if err := reconciler.Reconcile(ctx, second); err != nil {
		t.Fatalf("Reconcile(second) error = %v", err)
	}
	deletion := metav1.Now()
	first.DeletionTimestamp = &deletion
	if err := reconciler.Reconcile(ctx, first); err != nil {
		t.Fatalf("Reconcile(deleted first) error = %v", err)
	}

	routes := readRoutes(t, client, "octoba")
	if len(routes) != 1 || routes[0].URI != "github.com/zon/billing" {
		t.Errorf("routes = %#v, want only the billing route", routes)
	}
}

func TestReconcileFailedConfigKeepsLastGoodRoute(t *testing.T) {
	cfg := webhookOnlyConfig()
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	client := fake.NewSimpleClientset()
	status := &memoryStatus{}
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), status)
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	before := readRouteData(t, client, "octoba")
	cfg.Spec.Webhooks[0].Subject = "github.zon/orders.*"
	if err := reconciler.Reconcile(ctx, cfg); err == nil {
		t.Fatal("second Reconcile() error = nil, want an invalid webhook")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if after := readRouteData(t, client, "octoba"); after != before {
		t.Errorf("routes changed from %q to %q after a failed reconcile", before, after)
	}
}

func TestReconcileReportsRouteWriteFailureAndRetries(t *testing.T) {
	cfg := webhookOnlyConfig()
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.push"}}
	client := fake.NewSimpleClientset()
	status := &memoryStatus{}
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), status)
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}
	before := readRouteData(t, client, "octoba")

	writeErr := errors.New("webhook routes API unavailable")
	failWrites := true
	client.PrependReactor("update", "configmaps", func(ktesting.Action) (bool, runtime.Object, error) {
		if !failWrites {
			return false, nil, nil
		}
		return true, nil, writeErr
	})
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.issues"}}
	if err := reconciler.Reconcile(ctx, cfg); err == nil {
		t.Fatal("second Reconcile() error = nil, want a route write failure")
	}
	assertReady(t, status.last, "False", ReasonError)
	assertMessage(t, status.last, writeErr.Error())
	if after := readRouteData(t, client, "octoba"); after != before {
		t.Errorf("routes changed from %q to %q after a failed write", before, after)
	}

	failWrites = false
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("third Reconcile() error = %v", err)
	}
	routes := readRoutes(t, client, "octoba")
	if len(routes) != 1 || len(routes[0].Webhooks) != 1 ||
		routes[0].Webhooks[0].Subject != "github.zon/orders.issues" {
		t.Errorf("routes = %#v, want the retried route", routes)
	}
}

func TestReconcileAddsWebhookSubjectWithoutWildcard(t *testing.T) {
	cfg := webhookOnlyConfig()
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{Subject: "github.zon/orders.pr-comment"}}
	client := fake.NewSimpleClientset()
	stream := &controllerStream{info: &nats.StreamInfo{
		Created: fixedTime("2026-12-02T12:00:00Z"),
		State:   nats.StreamState{LastSeq: 1},
		Config:  nats.StreamConfig{Name: "octoba"},
	}}
	leases := client.CoordinationV1().Leases("octoba")
	reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), &memoryStatus{})
	reconciler.Kubernetes = client
	reconciler.Namespace = "octoba"
	reconciler.Stream = stream
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions("controller-test")

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	want := []string{"github.zon/orders.pr-comment"}
	if got := stream.info.Config.Subjects; !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects = %v, want %v", got, want)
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

func TestEnqueueConfigMapStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan *corev1.ConfigMap, 1)
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: "octoba"},
	}
	events <- configMap
	cancel()

	done := make(chan struct{})
	go func() {
		enqueueConfigMap(ctx, events, configMap)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("enqueueConfigMap blocked after its context was cancelled")
	}
}

func webhookOnlyConfig() *apply.OctobaConfig {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = nil
	cfg.Spec.Webhooks = nil
	return cfg
}

func readRoutes(t *testing.T, client *fake.Clientset, namespace string) []webhooks.Route {
	t.Helper()
	data := readRouteData(t, client, namespace)
	routes, err := webhooks.ParseRoutes([]byte(data))
	if err != nil {
		t.Fatalf("parse routes: %v", err)
	}
	return routes
}

func readRouteData(t *testing.T, client *fake.Clientset, namespace string) string {
	t.Helper()
	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(
		context.Background(),
		webhooks.RoutesConfigMapName,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get routes ConfigMap: %v", err)
	}
	return configMap.Data[webhooks.RoutesConfigMapKey]
}

func TestParseRoutesAcceptsListAndKeyedDocuments(t *testing.T) {
	list := "- uri: github.com/zon/orders\n  webhooks:\n    - subject: github.zon/orders.push\n"
	routes, err := webhooks.ParseRoutes([]byte(list))
	if err != nil || len(routes) != 1 || routes[0].URI != "github.com/zon/orders" {
		t.Fatalf("ParseRoutes(list) = %#v, %v", routes, err)
	}
	keyed := "github.com/zon/orders:\n  webhooks:\n    - subject: github.zon/orders.push\n"
	routes, err = webhooks.ParseRoutes([]byte(keyed))
	if err != nil || len(routes) != 1 || routes[0].URI != "github.com/zon/orders" {
		t.Fatalf("ParseRoutes(keyed) = %#v, %v", routes, err)
	}
	wrapped, err := webhooks.MarshalRoutes(routes)
	if err != nil {
		t.Fatalf("MarshalRoutes() error = %v", err)
	}
	if !strings.Contains(string(wrapped), "routes:") {
		t.Errorf("routes document = %q, want a routes key", wrapped)
	}
	var config webhooks.RouteConfig
	if err := yaml.Unmarshal(wrapped, &config); err != nil {
		t.Fatalf("decode routes document: %v", err)
	}
	if len(config.Routes) != 1 || config.Routes[0].URI != "github.com/zon/orders" {
		t.Errorf("decoded routes = %#v", config.Routes)
	}
}
