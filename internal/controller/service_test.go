package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestControllerEnqueueSendsEvent(t *testing.T) {
	cfg := testConfig()
	events := make(chan configEvent, 1)
	controller := &Controller{}

	controller.enqueue(context.Background(), events, storedConfig(t, cfg), true)

	select {
	case event := <-events:
		if event.config.Name != cfg.Name || !event.deleted {
			t.Errorf("event = %+v, want deleted %q", event, cfg.Name)
		}
	default:
		t.Fatal("enqueue() did not send an event")
	}
}

func TestControllerReconcileListsAndReconcilesConfigs(t *testing.T) {
	cfg := testConfig()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		stored,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("Ready condition = %+v, want True Reconciled", condition)
	}

	templates, err := dynamicClient.Resource(octobaConfigResource).Namespace("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list OctobaConfigs: %v", err)
	}
	if len(templates.Items) != 1 {
		t.Errorf("OctobaConfigs = %d, want 1", len(templates.Items))
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps = %d, want 2", len(configMaps.Items))
	}
	for _, configMap := range configMaps.Items {
		if len(configMap.OwnerReferences) != 1 || configMap.OwnerReferences[0].Name != cfg.Name {
			t.Errorf("work ConfigMap %q owner = %+v", configMap.Name, configMap.OwnerReferences)
		}
	}
}

func TestControllerReconcileContinuesAfterOneConfigFails(t *testing.T) {
	good := testConfig()
	bad := testConfig()
	bad.Name = "bad-config"
	bad.UID = "bad-uid"
	bad.Spec.OpenCodeSecret = "missing-opencode"

	storedBad := storedConfig(t, bad)
	storedGood := storedConfig(t, good)

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedBad, storedGood,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background(), bad, good); err == nil {
		t.Fatal("Reconcile() error = nil, want the failing config error")
	}

	failed, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", bad.Name)
	if err != nil {
		t.Fatalf("get failed OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(failed)
	if !ok || condition.Status != "False" || condition.Reason != ReasonMissingSecret {
		t.Errorf("failed Ready condition = %+v, want False MissingSecret", condition)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", good.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok = ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("reconciled Ready condition = %+v, want True Reconciled", condition)
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps = %d, want the 2 from the valid config", len(configMaps.Items))
	}
}

func TestControllerListConfigsContinuesAfterOneNamespaceFails(t *testing.T) {
	cfg := testConfig()
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{octobaConfigResource: "OctobaConfigList"},
		storedConfig(t, cfg),
	)
	goneErr := errors.New("namespace is gone")
	unavailableErr := errors.New("namespace is unavailable")
	dynamicClient.PrependReactor("list", "octobaconfigs", func(action ktesting.Action) (bool, runtime.Object, error) {
		switch action.GetNamespace() {
		case "gone":
			return true, nil, goneErr
		case "unavailable":
			return true, nil, unavailableErr
		default:
			return false, nil, nil
		}
	})
	controller := &Controller{Dynamic: dynamicClient}

	configs, err := controller.listConfigs(
		context.Background(),
		[]string{"gone", cfg.Namespace, "unavailable"},
	)
	if !errors.Is(err, goneErr) || !errors.Is(err, unavailableErr) {
		t.Fatalf("listConfigs() error = %v, want both namespace errors", err)
	}
	if len(configs) != 1 || configs[0].Name != cfg.Name {
		t.Fatalf("listConfigs() configs = %+v, want only %q", configs, cfg.Name)
	}
}

func TestControllerReconcileContinuesAfterOneNamespaceListFails(t *testing.T) {
	cfg := testConfig()
	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMapFor(t, "gone", cfg.Namespace)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, cfg),
	)
	listErr := errors.New("namespace is gone")
	dynamicClient.PrependReactor("list", "octobaconfigs", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "gone" {
			return true, nil, listErr
		}
		return false, nil, nil
	})
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
	}

	err := controller.Reconcile(context.Background())
	if !errors.Is(err, listErr) {
		t.Fatalf("Reconcile() error = %v, want the namespace list error", err)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("Ready condition = %+v, want True Reconciled", condition)
	}
}

func TestControllerStopRemovedNamespacesContinuesAfterOneNamespaceListFails(t *testing.T) {
	cfg := testConfig()
	kubernetesClient := fake.NewSimpleClientset()
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{octobaConfigResource: "OctobaConfigList"},
		storedConfig(t, cfg),
	)
	listErr := errors.New("namespace is gone")
	dynamicClient.PrependReactor("list", "octobaconfigs", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "gone" {
			return true, nil, listErr
		}
		return false, nil, nil
	})
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	controller.stopRemovedNamespaces(
		context.Background(),
		[]string{"gone", cfg.Namespace},
		[]string{"other"},
		controller.newReconciler(testCluster()),
		&DispatchService{},
	)

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "False" || condition.Reason != ReasonNamespaceNotAllowed {
		t.Errorf("Ready condition = %+v, want False NamespaceNotAllowed", condition)
	}
}

func TestControllerRunContinuesAfterOneConfigFails(t *testing.T) {
	good := testConfig()
	bad := testConfig()
	bad.Name = "bad-config"
	bad.UID = "bad-uid"
	bad.Spec.OpenCodeSecret = "missing-opencode"

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, bad), storedConfig(t, good),
	)
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		failed, badErr := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", bad.Name)
		reconciled, goodErr := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", good.Name)
		failedReady, failedOK := ReadyCondition(failed)
		reconciledReady, reconciledOK := ReadyCondition(reconciled)
		if badErr == nil && goodErr == nil && failedOK && reconciledOK &&
			failedReady.Status == "False" && failedReady.Reason == ReasonMissingSecret &&
			reconciledReady.Status == "True" && reconciledReady.Reason == ReasonReconciled {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf(
				"controller did not reconcile both configs: failed=%+v good=%+v errors=%v/%v",
				failedReady,
				reconciledReady,
				badErr,
				goodErr,
			)
		}
		time.Sleep(10 * time.Millisecond)
	}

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

func TestControllerRunWatchesOctobaConfigsClusterWide(t *testing.T) {
	allowed := testConfig()
	outside := testConfig()
	outside.Name = "github.com-zon-other"
	outside.Namespace = "other"
	outside.UID = "other-uid"

	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, outside), storedConfig(t, allowed),
	)
	consumers := newFakeConsumerClient()
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
		Consumers: consumers,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForReconciledConfig(t, dynamicClient, allowed)
	assertConfigNotReconciled(t, dynamicClient, outside)
	if !consumers.has(ConsumerName(allowed)) {
		t.Errorf("consumer %q was not created for the allowed config", ConsumerName(allowed))
	}
	if consumers.has(ConsumerName(outside)) {
		t.Errorf("consumer %q was created for the config outside repoNamespaces", ConsumerName(outside))
	}
	assertClusterWideConfigWatch(t, dynamicClient)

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

func TestControllerReconcileSkipsConfigsOutsideRepoNamespaces(t *testing.T) {
	allowed := testConfig()
	outside := testConfig()
	outside.Name = "github.com-zon-other"
	outside.Namespace = "other"
	outside.UID = "other-uid"

	kubernetesObjects := append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...)
	kubernetesObjects = append(kubernetesObjects, controllerSecretsIn("other")...)
	kubernetesClient := fake.NewSimpleClientset(kubernetesObjects...)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, outside), storedConfig(t, allowed),
	)
	consumers := newFakeConsumerClient()
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
		Consumers: consumers,
	}

	if err := controller.Reconcile(context.Background(), allowed, outside); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), allowed.Namespace, allowed.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "True" || condition.Reason != ReasonReconciled {
		t.Errorf("Ready condition = %+v, want True Reconciled", condition)
	}
	if !consumers.has(ConsumerName(allowed)) {
		t.Errorf("consumer %q was not created for the allowed config", ConsumerName(allowed))
	}

	assertConfigNotReconciled(t, dynamicClient, outside)
	if consumers.has(ConsumerName(outside)) {
		t.Errorf("consumer %q was created for the config outside repoNamespaces", ConsumerName(outside))
	}
	configMaps, err := kubernetesClient.CoreV1().ConfigMaps(outside.Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps in %q: %v", outside.Namespace, err)
	}
	if len(configMaps.Items) != 0 {
		t.Errorf("work ConfigMaps in %q = %d, want none", outside.Namespace, len(configMaps.Items))
	}
}

func TestControllerRunReloadsRepoNamespaces(t *testing.T) {
	orders := testConfig()
	added := testConfig()
	added.Name = "github.com-zon-added"
	added.Namespace = "added"
	added.UID = "added-uid"
	added.Spec.OpenCodeSecret = "added-opencode"

	kubernetesClient := fake.NewSimpleClientset(
		append(
			append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...),
			controllerSecretsIn("added")...,
		)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, orders), storedConfig(t, added),
	)
	preserveGenerationOnStatusUpdate(dynamicClient)
	messages := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   messages,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Second,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
		Consumers: newFakeConsumerClient(),
		Dispatch:  service,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForReconciledConfig(t, dynamicClient, orders)
	ordersLoop := waitForDispatchLoop(t, service, dispatchKey(orders))
	assertConfigNotReconciled(t, dynamicClient, added)
	waitForDispatchLoopCount(t, service, 1)

	updateClusterConfig(t, kubernetesClient, "added")
	waitForReconciledConfig(t, dynamicClient, added)
	waitForDispatchLoop(t, service, dispatchKey(added))
	waitForLifecycleSubscription(t, messages, ConsumerName(added))

	waitForDispatchLoopDone(t, ordersLoop)
	waitForReadyReason(t, dynamicClient, orders, "False", ReasonNamespaceNotAllowed)
	waitForDispatchLoopCount(t, service, 1)
	configMaps, err := kubernetesClient.CoreV1().ConfigMaps(orders.Namespace).List(
		context.Background(),
		metav1.ListOptions{},
	)
	if err != nil {
		t.Fatalf("list work ConfigMaps in %q: %v", orders.Namespace, err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps in %q = %d, want the 2 from before the namespace left", orders.Namespace, len(configMaps.Items))
	}
	workflowTemplates, err := dynamicClient.Resource(schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "workflowtemplates",
	}).Namespace(orders.Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list WorkflowTemplates in %q: %v", orders.Namespace, err)
	}
	if len(workflowTemplates.Items) != 2 {
		t.Errorf("WorkflowTemplates in %q = %d, want the 2 from before the namespace left", orders.Namespace, len(workflowTemplates.Items))
	}

	updateConfigGeneration(t, dynamicClient, orders, 1)
	updateConfigGeneration(t, dynamicClient, added, 1)
	waitForObservedGeneration(t, dynamicClient, added, 1)
	assertObservedGeneration(t, dynamicClient, orders, 0)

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

func TestControllerRunReloadsLimits(t *testing.T) {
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
	messages := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   messages,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
		Consumers: newFakeConsumerClient(),
		Dispatch:  service,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForReconciledConfig(t, dynamicClient, cfg)
	waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, messages, 1)

	limits := apply.LimitsConfig{
		NATSPayload:      "2M",
		DispatchAttempts: 9,
		DispatchTimeout:  "30m",
		WorkflowTTL:      "48h",
	}
	updateClusterConfigWithLimits(t, kubernetesClient, limits, "orders")

	waitForWorkflowTemplateTTL(t, dynamicClient, cfg.Namespace, "orders-manual", 48*time.Hour)
	waitForDispatchLoop(t, service, dispatchKey(cfg))

	if service.Attempts != limits.DispatchAttempts {
		t.Errorf("dispatch attempts = %d, want %d", service.Attempts, limits.DispatchAttempts)
	}
	if service.Timeout != 30*time.Minute {
		t.Errorf("dispatch timeout = %s, want 30m", service.Timeout)
	}
	if service.StreamName != "octoba" {
		t.Errorf("stream name = %q, want octoba", service.StreamName)
	}

	template := mustWorkflowTemplate(t, dynamicClient, cfg.Namespace, "orders-manual")
	env := workflowTemplateEnv(template)
	wantEnv := map[string]string{
		bootstrap.EnvNATSMaxPayload:   "2M",
		bootstrap.EnvDispatchAttempts: "9",
		bootstrap.EnvDispatchTimeout:  "30m",
		bootstrap.EnvWorkflowTTL:      "48h",
	}
	for name, want := range wantEnv {
		if env[name] != want {
			t.Errorf("workflow environment %s = %q, want %q", name, env[name], want)
		}
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps(cfg.Namespace).List(
		context.Background(),
		metav1.ListOptions{},
	)
	if err != nil {
		t.Fatalf("list work ConfigMaps in %q: %v", cfg.Namespace, err)
	}
	if len(configMaps.Items) != 2 {
		t.Errorf("work ConfigMaps in %q = %d, want 2", cfg.Namespace, len(configMaps.Items))
	}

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

func TestControllerRunWaitsForNATSAtStartup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	clusterConfig := testClusterConfigMap(t)
	clusterConfig.Data[bootstrap.ConfigMapKey] = strings.Replace(
		clusterConfig.Data[bootstrap.ConfigMapKey],
		"nats://nats.octoba.svc:4222",
		"nats://"+address,
		1,
	)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Data: map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		},
	}
	kubernetesClient := fake.NewSimpleClientset(clusterConfig, secret)
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())

	logs := &logRecorder{}
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
		Logger:     log.New(logs, "", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForLogCount(t, logs, "waiting for NATS", 1)
	select {
	case err := <-done:
		t.Fatalf("Run() error = %v, want it to keep waiting while NATS is down", err)
	case <-time.After(100 * time.Millisecond):
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v, want a clean stop during the wait", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func TestControllerStartsWhileNATSIsDownAndReconcilesWhenItReturns(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()
	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatalf("split address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}

	clusterConfig := testClusterConfigMap(t)
	clusterConfig.Data[bootstrap.ConfigMapKey] = strings.Replace(
		clusterConfig.Data[bootstrap.ConfigMapKey],
		"nats://nats.octoba.svc:4222",
		"nats://"+address,
		1,
	)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Data: map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
		},
	}

	cfg := testConfig()
	kubernetesClient := fake.NewSimpleClientset(
		append([]runtime.Object{clusterConfig, secret}, testControllerSecrets()...)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, cfg),
	)

	logs := &logRecorder{}
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Logger:       log.New(logs, "", 0),
		Workflows:    newRecordingWorkflowCreator(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForLogCount(t, logs, "waiting for NATS", 1)

	server := startControllerNATSPort(t, port)
	connection, err := nats.Connect(server.ClientURL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(connection.Close)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	if _, err := jetstream.AddStream(&nats.StreamConfig{
		Name:     "octoba",
		Subjects: []string{"orders.created", "orders.manual"},
	}); err != nil {
		t.Fatalf("add stream: %v", err)
	}

	waitForReconciledConfig(t, dynamicClient, cfg)
	if logs.count("waiting for NATS") < 1 {
		t.Error("controller did not log that it was waiting for NATS")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v, want a clean stop", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop after its context was cancelled")
	}
}

func TestControllerRunRejectsInvalidNATSSecretWithoutRetrying(t *testing.T) {
	tests := []struct {
		name   string
		secret *corev1.Secret
		want   string
	}{
		{
			name: "missing Secret",
			want: "NATS Secret",
		},
		{
			name: "multiple auth methods",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
				Data: map[string][]byte{
					"token":    []byte("secret"),
					"username": []byte("octoba"),
					"password": []byte("secret"),
				},
			},
			want: "multiple auth methods",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects := []runtime.Object{testClusterConfigMap(t)}
			if tt.secret != nil {
				objects = append(objects, tt.secret)
			}
			kubernetesClient := fake.NewSimpleClientset(objects...)
			dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())

			logs := &logRecorder{}
			controller := &Controller{
				Kubernetes: kubernetesClient,
				Dynamic:    dynamicClient,
				Namespace:  "octoba",
				Logger:     log.New(logs, "", 0),
			}

			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := controller.Run(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run() error = %v, want the invalid Secret reason", err)
			}
			if logs.count("waiting for NATS") != 0 {
				t.Errorf("Run() retried an invalid Secret")
			}
		})
	}
}

func TestControllerRunExitsWhenNATSConnectionCloses(t *testing.T) {
	kubernetesClient := fake.NewSimpleClientset(testClusterConfigMap(t))
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
	)
	service := &DispatchService{
		Messages:   newLifecycleMessageStream(),
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	connection := make(chan connectionEvent, 2)
	closed := make(chan error, 1)
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Hour,
		Stream:       testConsumerStream(0, nil),
		Consumers:    newFakeConsumerClient(),
		Messages:     service.Messages,
		Dispatch:     service,
		Connection:   connection,
		Closed:       closed,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	closed <- errors.New("nats: authorization violation")

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "authorization") {
			t.Fatalf("Run() error = %v, want the NATS close reason", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop after the NATS connection closed")
	}
}

func TestConnectionNotifierSerializesNotifications(t *testing.T) {
	events := make(chan connectionEvent, 2)
	notifier := newConnectionNotifier(events, func() bool { return true })
	notifier.mu.Lock()

	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		close(started)
		notifier.notify()
		close(done)
	}()
	<-started

	select {
	case <-done:
		notifier.mu.Unlock()
		t.Fatal("notify returned without the lock")
	case <-time.After(20 * time.Millisecond):
	}

	notifier.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("notify did not return after the lock was released")
	}

	select {
	case event := <-events:
		if !event.connected {
			t.Fatalf("connection event connected = %t, want true", event.connected)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notify did not send a connection event")
	}
}

func TestControllerRunKeepsLastGoodClusterConfigOnMalformedConfigMap(t *testing.T) {
	cfg := testConfig()
	outside := testConfig()
	outside.Name = "github.com-zon-added"
	outside.Namespace = "added"
	outside.UID = "added-uid"
	outside.Spec.OpenCodeSecret = "added-opencode"

	kubernetesClient := fake.NewSimpleClientset(
		append(
			append([]runtime.Object{testClusterConfigMap(t)}, testControllerSecrets()...),
			controllerSecretsIn("added")...,
		)...,
	)
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		storedConfig(t, cfg), storedConfig(t, outside),
	)
	messages := newLifecycleMessageStream()
	service := &DispatchService{
		Messages:   messages,
		StreamName: "octoba",
		Workflows:  newRecordingWorkflowCreator(),
		Attempts:   5,
		Timeout:    time.Hour,
	}
	logs := &logRecorder{}
	controller := &Controller{
		Kubernetes:   kubernetesClient,
		Dynamic:      dynamicClient,
		Namespace:    "octoba",
		ResyncPeriod: time.Second,
		Logger:       log.New(logs, "", 0),
		Stream: &controllerStream{info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba"},
		}},
		Consumers: newFakeConsumerClient(),
		Dispatch:  service,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- controller.Run(ctx)
	}()

	waitForReconciledConfig(t, dynamicClient, cfg)
	waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForLifecycleSubscriptions(t, messages, 1)
	assertConfigNotReconciled(t, dynamicClient, outside)
	waitForWorkflowTemplateTTL(t, dynamicClient, cfg.Namespace, "orders-manual", 24*time.Hour)

	updateClusterConfigData(t, kubernetesClient, "repoNamespaces:\n  - orders\n  - added\nnats: [unclosed\n")
	waitForLogCount(t, logs, "reload cluster config", 1)
	// Let any duplicate update events finish, then wait for the next resync to
	// retry the failed reload.
	time.Sleep(200 * time.Millisecond)
	retries := logs.count("reload cluster config")
	waitForLogCount(t, logs, "reload cluster config", retries+1)

	waitForReconciledConfig(t, dynamicClient, cfg)
	if messages.subscription(ConsumerName(cfg)) == nil {
		t.Errorf("consumer %q was not kept after a malformed cluster ConfigMap", ConsumerName(cfg))
	}
	assertConfigNotReconciled(t, dynamicClient, outside)
	waitForWorkflowTemplateTTL(t, dynamicClient, cfg.Namespace, "orders-manual", 24*time.Hour)
	if service.Attempts != 5 {
		t.Errorf("dispatch attempts = %d, want the last good 5", service.Attempts)
	}
	if service.Timeout != time.Hour {
		t.Errorf("dispatch timeout = %s, want the last good 1h", service.Timeout)
	}
	waitForDispatchLoop(t, service, dispatchKey(cfg))
	waitForDispatchLoopCount(t, service, 1)

	limits := apply.LimitsConfig{
		NATSPayload:      "2M",
		DispatchAttempts: 9,
		DispatchTimeout:  "30m",
		WorkflowTTL:      "48h",
	}
	updateClusterConfigWithLimits(t, kubernetesClient, limits, "orders")

	waitForWorkflowTemplateTTL(t, dynamicClient, cfg.Namespace, "orders-manual", 48*time.Hour)
	waitForDispatchLoop(t, service, dispatchKey(cfg))
	if service.Attempts != limits.DispatchAttempts {
		t.Errorf("dispatch attempts = %d, want %d", service.Attempts, limits.DispatchAttempts)
	}
	if service.Timeout != 30*time.Minute {
		t.Errorf("dispatch timeout = %s, want 30m", service.Timeout)
	}
	assertConfigNotReconciled(t, dynamicClient, outside)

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

type logRecorder struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (r *logRecorder) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buffer.Write(data)
}

func (r *logRecorder) count(text string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Count(r.buffer.String(), text)
}

func waitForLifecycleSubscription(t *testing.T, stream *lifecycleMessageStream, consumer string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if stream.subscription(consumer) != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("consumer %q was not subscribed", consumer)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForLogCount(t *testing.T, logs *logRecorder, text string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if count := logs.count(text); count >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("log %q count = %d, want at least %d", text, logs.count(text), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func updateClusterConfigData(t *testing.T, client *fake.Clientset, data string) {
	t.Helper()
	current, err := client.CoreV1().ConfigMaps("octoba").Get(
		context.Background(),
		bootstrap.ConfigMapName,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	current.Data = map[string]string{bootstrap.ConfigMapKey: data}
	if _, err := client.CoreV1().ConfigMaps("octoba").Update(
		context.Background(),
		current,
		metav1.UpdateOptions{},
	); err != nil {
		t.Fatalf("update cluster ConfigMap: %v", err)
	}
}

func waitForWorkflowTemplateTTL(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	namespace string,
	name string,
	want time.Duration,
) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		template, err := getWorkflowTemplate(client, namespace, name)
		if err == nil && template.Spec.TTLStrategy != nil &&
			template.Spec.TTLStrategy.SecondsAfterCompletion != nil &&
			time.Duration(*template.Spec.TTLStrategy.SecondsAfterCompletion)*time.Second == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("WorkflowTemplate %s/%s TTL did not become %s", namespace, name, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mustWorkflowTemplate(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	namespace string,
	name string,
) *apply.WorkflowTemplate {
	t.Helper()
	template, err := getWorkflowTemplate(client, namespace, name)
	if err != nil {
		t.Fatalf("get WorkflowTemplate %s/%s: %v", namespace, name, err)
	}
	return template
}

func getWorkflowTemplate(
	client *dynamicfake.FakeDynamicClient,
	namespace string,
	name string,
) (*apply.WorkflowTemplate, error) {
	object, err := client.Resource(schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "workflowtemplates",
	}).Namespace(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(object.Object)
	if err != nil {
		return nil, err
	}
	template := &apply.WorkflowTemplate{}
	if err := json.Unmarshal(data, template); err != nil {
		return nil, err
	}
	return template, nil
}

func workflowTemplateEnv(template *apply.WorkflowTemplate) map[string]string {
	env := make(map[string]string)
	if template == nil || len(template.Spec.Templates) == 0 || template.Spec.Templates[0].Container == nil {
		return env
	}
	for _, variable := range template.Spec.Templates[0].Container.Env {
		env[variable.Name] = variable.Value
	}
	return env
}

func waitForObservedGeneration(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	cfg *apply.OctobaConfig,
	want int64,
) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		stored, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
		if err == nil && stored.Status.ObservedGeneration == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf(
				"OctobaConfig %s/%s observedGeneration did not become %d",
				cfg.Namespace,
				cfg.Name,
				want,
			)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertObservedGeneration(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	cfg *apply.OctobaConfig,
	want int64,
) {
	t.Helper()
	stored, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get OctobaConfig %s/%s: %v", cfg.Namespace, cfg.Name, err)
	}
	if stored.Status.ObservedGeneration != want {
		t.Errorf(
			"OctobaConfig %s/%s observedGeneration = %d, want %d",
			cfg.Namespace,
			cfg.Name,
			stored.Status.ObservedGeneration,
			want,
		)
	}
}

// preserveGenerationOnStatusUpdate makes the fake dynamic client match the
// Kubernetes status subresource: status writes update only status and cannot
// overwrite spec or metadata written concurrently by another client.
func preserveGenerationOnStatusUpdate(client *dynamicfake.FakeDynamicClient) {
	client.PrependReactor("update", "octobaconfigs", func(action ktesting.Action) (bool, runtime.Object, error) {
		update, ok := action.(ktesting.UpdateAction)
		if !ok || update.GetSubresource() != "status" {
			return false, nil, nil
		}
		incoming, ok := update.GetObject().(*unstructured.Unstructured)
		if !ok {
			return false, nil, nil
		}
		current, err := client.Tracker().Get(
			octobaConfigResource,
			update.GetNamespace(),
			incoming.GetName(),
		)
		if err != nil {
			return true, nil, err
		}
		merged := current.DeepCopyObject().(*unstructured.Unstructured)
		if status, ok := incoming.Object["status"]; ok {
			merged.Object["status"] = status
		} else {
			delete(merged.Object, "status")
		}
		if err := client.Tracker().Update(
			octobaConfigResource,
			merged,
			update.GetNamespace(),
		); err != nil {
			return true, nil, err
		}
		return true, merged, nil
	})
}

func updateConfigGeneration(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	cfg *apply.OctobaConfig,
	generation int64,
) {
	t.Helper()
	resource := client.Resource(octobaConfigResource).Namespace(cfg.Namespace)
	stored, err := resource.Get(context.Background(), cfg.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OctobaConfig %s/%s: %v", cfg.Namespace, cfg.Name, err)
	}
	stored.SetGeneration(generation)
	if _, err := resource.Update(context.Background(), stored, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update OctobaConfig %s/%s: %v", cfg.Namespace, cfg.Name, err)
	}
}

func waitForReconciledConfig(t *testing.T, client *dynamicfake.FakeDynamicClient, cfg *apply.OctobaConfig) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		reconciled, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
		if err == nil {
			condition, ok := ReadyCondition(reconciled)
			if ok && condition.Status == "True" && condition.Reason == ReasonReconciled {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("OctobaConfig %s/%s was not reconciled", cfg.Namespace, cfg.Name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForReadyReason(
	t *testing.T,
	client *dynamicfake.FakeDynamicClient,
	cfg *apply.OctobaConfig,
	status string,
	reason string,
) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		stored, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
		if err == nil {
			condition, ok := ReadyCondition(stored)
			if ok && condition.Status == status && condition.Reason == reason {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf(
				"OctobaConfig %s/%s Ready did not become %s %s",
				cfg.Namespace,
				cfg.Name,
				status,
				reason,
			)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertConfigNotReconciled(t *testing.T, client *dynamicfake.FakeDynamicClient, cfg *apply.OctobaConfig) {
	t.Helper()
	stored, err := apply.NewOctobaConfigStore(client).Get(context.Background(), cfg.Namespace, cfg.Name)
	if err != nil {
		t.Fatalf("get OctobaConfig %s/%s: %v", cfg.Namespace, cfg.Name, err)
	}
	if condition, ok := ReadyCondition(stored); ok {
		t.Errorf("OctobaConfig %s/%s status = %+v, want no status", cfg.Namespace, cfg.Name, condition)
	}
}

func assertClusterWideConfigWatch(t *testing.T, client *dynamicfake.FakeDynamicClient) {
	t.Helper()
	var namespaces []string
	for _, action := range client.Actions() {
		if action.GetVerb() == "watch" && action.GetResource() == octobaConfigResource {
			namespaces = append(namespaces, action.GetNamespace())
		}
	}
	if len(namespaces) != 1 || namespaces[0] != "" {
		t.Errorf("OctobaConfig watch namespaces = %q, want one cluster-wide watch", namespaces)
	}
}

func storedConfig(t *testing.T, cfg *apply.OctobaConfig) *unstructured.Unstructured {
	t.Helper()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)
	return stored
}

func TestNamespaceFromEnvironment(t *testing.T) {
	t.Run("environment", func(t *testing.T) {
		got, err := NamespaceFromEnvironment(func(name string) string {
			if name == EnvNamespace {
				return "octoba"
			}
			return ""
		})
		if err != nil {
			t.Fatalf("NamespaceFromEnvironment() error = %v", err)
		}
		if got != "octoba" {
			t.Errorf("namespace = %q, want octoba", got)
		}
	})

	t.Run("service account file", func(t *testing.T) {
		original := namespaceFile
		t.Cleanup(func() { namespaceFile = original })
		namespaceFile = filepath.Join(t.TempDir(), "namespace")
		if err := os.WriteFile(namespaceFile, []byte("from-file\n"), 0o600); err != nil {
			t.Fatalf("write namespace file: %v", err)
		}

		got, err := NamespaceFromEnvironment(func(string) string { return "" })
		if err != nil {
			t.Fatalf("NamespaceFromEnvironment() error = %v", err)
		}
		if got != "from-file" {
			t.Errorf("namespace = %q, want from-file", got)
		}
	})

	t.Run("missing", func(t *testing.T) {
		original := namespaceFile
		t.Cleanup(func() { namespaceFile = original })
		namespaceFile = filepath.Join(t.TempDir(), "missing")

		if _, err := NamespaceFromEnvironment(func(string) string { return "" }); err == nil {
			t.Fatal("NamespaceFromEnvironment() error = nil, want missing namespace")
		}
	})
}

func TestControllerReconcileWritesMissingSecretStatus(t *testing.T) {
	cfg := testConfig()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	stored := &unstructured.Unstructured{Object: object}
	stored.SetAPIVersion(apply.OctobaConfigAPIVersion)
	stored.SetKind(apply.OctobaConfigKind)

	kubernetesClient := fake.NewSimpleClientset(testClusterConfigMap(t))
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			octobaConfigResource: "OctobaConfigList",
			{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflowtemplates"}: "WorkflowTemplateList",
		},
		stored,
	)
	controller := &Controller{
		Kubernetes: kubernetesClient,
		Dynamic:    dynamicClient,
		Namespace:  "octoba",
	}

	if err := controller.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile() error = nil, want a missing Secret")
	}

	reconciled, err := apply.NewOctobaConfigStore(dynamicClient).Get(context.Background(), "orders", cfg.Name)
	if err != nil {
		t.Fatalf("get reconciled OctobaConfig: %v", err)
	}
	condition, ok := ReadyCondition(reconciled)
	if !ok || condition.Status != "False" || condition.Reason != ReasonMissingSecret {
		t.Errorf("Ready condition = %+v, want False MissingSecret", condition)
	}

	configMaps, err := kubernetesClient.CoreV1().ConfigMaps("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list work ConfigMaps: %v", err)
	}
	if len(configMaps.Items) != 0 {
		t.Errorf("work ConfigMaps = %d, want 0", len(configMaps.Items))
	}
}

func TestControllerEnqueueStopsWhenContextIsDone(t *testing.T) {
	cfg := testConfig()
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg)
	if err != nil {
		t.Fatalf("encode OctobaConfig: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	events := make(chan configEvent)
	controller := &Controller{}
	done := make(chan struct{})
	go func() {
		controller.enqueue(ctx, events, &unstructured.Unstructured{Object: object}, false)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("enqueue() did not stop after its context was cancelled")
	}
}

func testClusterConfigMap(t *testing.T) *corev1.ConfigMap {
	t.Helper()
	return testClusterConfigMapFor(t, "orders")
}

func testClusterConfigMapFor(t *testing.T, namespaces ...string) *corev1.ConfigMap {
	t.Helper()
	return testClusterConfigMapWithLimits(t, testLimits(), namespaces...)
}

func testClusterConfigMapWithLimits(
	t *testing.T,
	limits apply.LimitsConfig,
	namespaces ...string,
) *corev1.ConfigMap {
	t.Helper()
	data := "repoNamespaces:\n"
	for _, namespace := range namespaces {
		data += "- " + namespace + "\n"
	}
	data += fmt.Sprintf(`nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: basic
  tls: false
  stream: octoba
limits:
  natsPayload: %s
  dispatchAttempts: %d
  dispatchTimeout: %s
  workflowTTL: %s
`, limits.NATSPayload, limits.DispatchAttempts, limits.DispatchTimeout, limits.WorkflowTTL)
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      bootstrap.ConfigMapName,
			Namespace: "octoba",
		},
		Data: map[string]string{bootstrap.ConfigMapKey: data},
	}
}

func testLimits() apply.LimitsConfig {
	return apply.LimitsConfig{
		NATSPayload:      "1M",
		DispatchAttempts: 5,
		DispatchTimeout:  "1h",
		WorkflowTTL:      "24h",
	}
}

func updateClusterConfig(t *testing.T, client *fake.Clientset, namespaces ...string) {
	t.Helper()
	updateClusterConfigWithLimits(t, client, testLimits(), namespaces...)
}

func updateClusterConfigWithLimits(
	t *testing.T,
	client *fake.Clientset,
	limits apply.LimitsConfig,
	namespaces ...string,
) {
	t.Helper()
	current, err := client.CoreV1().ConfigMaps("octoba").Get(
		context.Background(),
		bootstrap.ConfigMapName,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get cluster ConfigMap: %v", err)
	}
	current.Data = testClusterConfigMapWithLimits(t, limits, namespaces...).Data
	if _, err := client.CoreV1().ConfigMaps("octoba").Update(
		context.Background(),
		current,
		metav1.UpdateOptions{},
	); err != nil {
		t.Fatalf("update cluster ConfigMap: %v", err)
	}
}

func testControllerSecrets() []runtime.Object {
	return controllerSecretsIn("orders")
}

func controllerSecretsIn(namespace string) []runtime.Object {
	return []runtime.Object{
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: namespace},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: namespace},
			Data:       map[string][]byte{apply.GitPrivateKey: []byte("key")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: namespace},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "workflow-secret", Namespace: namespace},
			Data:       map[string][]byte{"key": []byte("value")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      namespace + "-opencode",
				Namespace: namespace,
			},
			Data: map[string][]byte{apply.OpenCodeConfigKey: []byte("{}")},
		},
	}
}
