package apply

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestApplyOctobaConfigWritesSecretsThenAppliesResource(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
octobaNamespace: octoba
image: ghcr.io/zon/work:1.0.0
model: anthropic/claude-sonnet-5-5
repos:
  - github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client: client,
		configs: map[string]*OctobaConfig{
			"orders/" + renderTestIdentity().Identifier: {
				ObjectMeta: metav1.ObjectMeta{
					Name:       renderTestIdentity().Identifier,
					Namespace:  "orders",
					Generation: 2,
				},
				Status: OctobaConfigStatus{
					ObservedGeneration: 2,
					Conditions: []OctobaCondition{{
						Type:   "Ready",
						Status: "True",
						Reason: "Reconciled",
					}},
				},
			},
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:           &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:       octobaApplyClusterConfig("orders"),
		Identity:      renderTestIdentity(),
		GitPrivateKey: []byte("private-key"),
		ModelAPIKeys:  map[string][]byte{"anthropic": []byte("api-key")},
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}

	if got, want := store.events, []string{"apply", "get"}; !octobaApplyEqualStrings(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	if got := store.secretNamesAtApply; !containsString(got, GitSecretName) {
		t.Fatalf("Secrets present when the resource was applied = %v, want the git Secret", got)
	}

	git, err := client.CoreV1().Secrets("orders").Get(context.Background(), GitSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get git Secret: %v", err)
	}
	if got := string(git.Data[GitPrivateKey]); got != "private-key" {
		t.Errorf("git private key = %q, want private-key", got)
	}

	openCode := store.applied.Spec.OpenCodeSecret
	if openCode == "" {
		t.Fatal("applied OctobaConfig has no openCodeSecret")
	}
	if !containsString(store.secretNamesAtApply, openCode) {
		t.Fatalf("Secrets present when the resource was applied = %v, want %q", store.secretNamesAtApply, openCode)
	}
	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), openCode, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OpenCode Secret: %v", err)
	}
	if got := openCodeSecretKeys(t, secret)["anthropic"]; got != "api-key" {
		t.Errorf("anthropic key = %q, want api-key", got)
	}
	if store.applied.Spec.Image == nil || store.applied.Spec.Image.Tag != "1.0.0" {
		t.Errorf("applied image = %#v, want the converted image", store.applied.Spec.Image)
	}
	if store.applied.Spec.Git == nil ||
		store.applied.Spec.Git.User.Name != config.DefaultGitUserName ||
		store.applied.Spec.Git.User.Email != config.DefaultGitUserEmail {
		t.Errorf("applied git = %#v, want the default Git identity", store.applied.Spec.Git)
	}
	if got := store.applied.Labels[ManagedByLabel]; got != managedByValue {
		t.Errorf("managed-by label = %q, want %q", got, managedByValue)
	}
	if got := store.applied.Annotations[RepositoryAnnotation]; got != renderTestIdentity().Annotation {
		t.Errorf("repository annotation = %q, want %q", got, renderTestIdentity().Annotation)
	}
}

func TestApplyOctobaConfigWaitsForAppliedGeneration(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client:          client,
		applyGeneration: 4,
		statuses: []*OctobaConfig{
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 3, "True", "Reconciled"),
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 4, "True", "Reconciled"),
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:       client,
		Configs:      store,
		Timeout:      time.Second,
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}

	if store.gets != 2 {
		t.Errorf("Get calls = %d, want 2", store.gets)
	}
}

func TestApplyOctobaConfigTimesOutWithLastCondition(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client: client,
		statuses: []*OctobaConfig{
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "False", "ConsumerFailed"),
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:       client,
		Configs:      store,
		Timeout:      5 * time.Millisecond,
		PollInterval: time.Millisecond,
	})
	if err == nil {
		t.Fatal("ApplyOctobaConfig() error = nil, want a timeout")
	}
	for _, part := range []string{"timed out", "ConsumerFailed", "Ready=False"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func TestApplyOctobaConfigCancelsGetAtTimeout(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client:   client,
		blockGet: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err := ApplyOctobaConfig(ctx, OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:       client,
		Configs:      store,
		Timeout:      10 * time.Millisecond,
		PollInterval: time.Millisecond,
	})
	if err == nil {
		t.Fatal("ApplyOctobaConfig() error = nil, want a timeout")
	}
	for _, part := range []string{"timed out", "before the controller wrote a Ready condition"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
}

func TestApplyOctobaConfigFailsOnFinalReadyReason(t *testing.T) {
	reasons := []string{
		"Invalid",
		"MissingSecret",
		"StreamRejectedSubject",
		"NameConflict",
		"NamespaceNotAllowed",
	}
	for _, reason := range reasons {
		t.Run(reason, func(t *testing.T) {
			cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
			client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
			status := octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "False", reason)
			status.Status.Conditions[0].Message = "the controller reported a final problem"
			store := &octobaApplyRecordingStore{
				client:   client,
				statuses: []*OctobaConfig{status},
			}

			err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
				Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
				Cluster:  octobaApplyClusterConfig("orders"),
				Identity: renderTestIdentity(),
			}, OctobaApplyRuntime{
				Client:       client,
				Configs:      store,
				Timeout:      time.Second,
				PollInterval: time.Millisecond,
			})
			if err == nil {
				t.Fatal("ApplyOctobaConfig() error = nil, want a final problem")
			}
			if strings.Contains(err.Error(), "timed out") {
				t.Errorf("error = %q, want a final problem instead of a timeout", err)
			}
			for _, part := range []string{reason, "Ready=False", "the controller reported a final problem"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
			if store.gets != 1 {
				t.Errorf("Get calls = %d, want 1 before the final problem stops the wait", store.gets)
			}
		})
	}
}

func TestApplyOctobaConfigWaitsOnTransientReadyReason(t *testing.T) {
	for _, reason := range []string{"StreamEpochChanged", "ConsumerFailed"} {
		t.Run(reason, func(t *testing.T) {
			cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
			client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
			store := &octobaApplyRecordingStore{
				client: client,
				statuses: []*OctobaConfig{
					octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "False", reason),
					octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "True", "Reconciled"),
				},
			}

			err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
				Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
				Cluster:  octobaApplyClusterConfig("orders"),
				Identity: renderTestIdentity(),
			}, OctobaApplyRuntime{
				Client:       client,
				Configs:      store,
				Timeout:      time.Second,
				PollInterval: time.Millisecond,
			})
			if err != nil {
				t.Fatalf("ApplyOctobaConfig() error = %v", err)
			}
			if store.gets != 2 {
				t.Errorf("Get calls = %d, want 2", store.gets)
			}
		})
	}
}

func TestApplyOctobaConfigIgnoresFinalConditionForOlderGeneration(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client:          client,
		applyGeneration: 2,
		statuses: []*OctobaConfig{
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "False", "MissingSecret"),
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 2, "True", "Reconciled"),
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:       client,
		Configs:      store,
		Timeout:      time.Second,
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}
	if store.gets != 2 {
		t.Errorf("Get calls = %d, want 2", store.gets)
	}
}

func TestApplyOctobaConfigIgnoresFinalConditionWithZeroObservedGeneration(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	stale := octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "False", "MissingSecret")
	stale.Status.ObservedGeneration = 0
	stale.Status.Conditions[0].ObservedGeneration = 0
	store := &octobaApplyRecordingStore{
		client:          client,
		applyGeneration: 2,
		statuses: []*OctobaConfig{
			stale,
			octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 2, "True", "Reconciled"),
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:       client,
		Configs:      store,
		Timeout:      time.Second,
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}
	if store.gets != 2 {
		t.Errorf("Get calls = %d, want 2", store.gets)
	}
}

func TestApplyOctobaConfigReusesExistingOpenCodeKey(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    prompt: review the order
`)
	identity := renderTestIdentity()
	existing := openCodeTestSecret("orders", map[string]string{"anthropic": "existing-key"})
	existing.Name = RenderOpenCodeSecretName(identity.Identifier, cfg.Name)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"), existing)
	store := &octobaApplyRecordingStore{
		client:  client,
		configs: map[string]*OctobaConfig{"orders/" + identity.Identifier: octobaApplyReadyStatus(identity.Identifier, "orders", 1, "True", "Reconciled")},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: identity,
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}

	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), existing.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get OpenCode Secret: %v", err)
	}
	if got := openCodeSecretKeys(t, secret)["anthropic"]; got != "existing-key" {
		t.Errorf("anthropic key = %q, want existing-key", got)
	}
}

func TestApplyOctobaConfigFailsWithoutOpenCodeKey(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    prompt: review the order
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{client: client}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err == nil {
		t.Fatal("ApplyOctobaConfig() error = nil, want a missing key error")
	}
	for _, part := range []string{"anthropic", "--model-api-key"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.events) != 0 {
		t.Errorf("events = %v, want no OctobaConfig apply", store.events)
	}
}

func TestApplyOctobaConfigWithoutModelWritesNoOpenCodeSecret(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client:  client,
		configs: map[string]*OctobaConfig{"orders/" + renderTestIdentity().Identifier: octobaApplyReadyStatus(renderTestIdentity().Identifier, "orders", 1, "True", "Reconciled")},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}
	if store.applied.Spec.OpenCodeSecret != "" {
		t.Errorf("openCodeSecret = %q, want empty", store.applied.Spec.OpenCodeSecret)
	}
	secrets, err := client.CoreV1().Secrets("orders").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list Secrets: %v", err)
	}
	for _, secret := range secrets.Items {
		if strings.HasSuffix(secret.Name, "-opencode") {
			t.Errorf("OpenCode Secret %q exists, want none", secret.Name)
		}
		if secret.Name == GitSecretName {
			t.Errorf("git Secret %q exists, want none without repos", secret.Name)
		}
	}
}

func TestApplyOctobaConfigAcceptsWebhookOnlyConfig(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
webhooks:
  github.zon/orders.push:
    events: [Push]
`)
	identity := renderTestIdentity()
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{
		client: client,
		configs: map[string]*OctobaConfig{
			"orders/" + identity.Identifier: octobaApplyReadyStatus(
				identity.Identifier,
				"orders",
				1,
				"True",
				"Reconciled",
			),
		},
	}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: identity,
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err != nil {
		t.Fatalf("ApplyOctobaConfig() error = %v", err)
	}
	if len(store.applied.Spec.Webhooks) != 1 {
		t.Fatalf("webhooks = %#v, want one webhook", store.applied.Spec.Webhooks)
	}
	webhook := store.applied.Spec.Webhooks[0]
	if webhook.Subject != "github.zon/orders.push" {
		t.Errorf("subject = %q, want github.zon/orders.push", webhook.Subject)
	}
	if want := []string{"push"}; !reflect.DeepEqual(webhook.Events, want) {
		t.Errorf("events = %v, want %v", webhook.Events, want)
	}
}

func TestApplyOctobaConfigRejectsInvalidWebhooksBeforeWriting(t *testing.T) {
	tests := []struct {
		name     string
		webhooks map[string]*config.Webhook
		contains []string
	}{
		{
			name:     "wildcard subject",
			webhooks: map[string]*config.Webhook{"github.zon/orders.*": {}},
			contains: []string{"webhooks.github.zon/orders.*", "wildcard"},
		},
		{
			name: "invalid event",
			webhooks: map[string]*config.Webhook{
				"github.zon/orders.push": {Events: []string{"pull_request.opened"}},
			},
			contains: []string{"webhooks.github.zon/orders.push.events[0]", "pull_request.opened"},
		},
		{
			name: "invalid filter path",
			webhooks: map[string]*config.Webhook{
				"github.zon/orders.push": {
					Filters: config.Filters{
						Require: []config.Filter{{Path: "sender..login", Values: []string{"zon"}}},
					},
				},
			},
			contains: []string{
				"webhooks.github.zon/orders.push.filters.require[0].path",
				"empty segment",
			},
		},
		{
			name: "missing filter values",
			webhooks: map[string]*config.Webhook{
				"github.zon/orders.push": {
					Filters: config.Filters{
						Reject: []config.Filter{{Path: "sender.login"}},
					},
				},
			},
			contains: []string{
				"webhooks.github.zon/orders.push.filters.reject[0].values",
				"required",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				File:            ".octoba/config.yaml",
				Name:            "config",
				Namespace:       "orders",
				OctobaNamespace: "octoba",
				PublishImage:    config.DefaultPublishImage(),
				Webhooks:        tt.webhooks,
			}
			client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
			store := &octobaApplyRecordingStore{client: client}

			err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
				Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
				Cluster:  octobaApplyClusterConfig("orders"),
				Identity: renderTestIdentity(),
			}, OctobaApplyRuntime{Client: client, Configs: store})
			if err == nil {
				t.Fatal("ApplyOctobaConfig() error = nil, want an invalid webhook")
			}
			for _, part := range tt.contains {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error = %q, want it to contain %q", err, part)
				}
			}
			if len(store.events) != 0 {
				t.Errorf("events = %v, want no OctobaConfig apply", store.events)
			}
			assertOctobaApplySecrets(t, client, "orders", []string{NATSSecretName})
		})
	}
}

func TestApplyOctobaConfigRejectsNamespaceOutsideRepoNamespaces(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	store := &octobaApplyRecordingStore{client: client}

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("billing"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{Client: client, Configs: store})
	if err == nil {
		t.Fatal("ApplyOctobaConfig() error = nil, want a disallowed namespace error")
	}
	for _, part := range []string{"orders", "repoNamespaces"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(store.events) != 0 {
		t.Errorf("events = %v, want no OctobaConfig apply", store.events)
	}
	assertOctobaApplySecrets(t, client, "orders", []string{NATSSecretName})
}

func TestApplyOctobaConfigRejectsMissingCRD(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: orders
triggers:
  orders.created:
    command: [run]
`)
	client := fake.NewSimpleClientset(octobaApplyNATSSecret("orders"))
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())

	err := ApplyOctobaConfig(context.Background(), OctobaApplyInputs{
		Set:      &config.Set{Configs: []*config.Config{cfg}, OctobaNamespace: "octoba"},
		Cluster:  octobaApplyClusterConfig("orders"),
		Identity: renderTestIdentity(),
	}, OctobaApplyRuntime{
		Client:  client,
		Configs: NewOctobaConfigStore(dynamicClient),
	})
	if err == nil {
		t.Fatal("ApplyOctobaConfig() error = nil, want a missing CRD error")
	}
	for _, part := range []string{"OctobaConfig", "CRD", OctobaConfigCRDName} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertOctobaApplySecrets(t, client, "orders", []string{NATSSecretName})
}

func TestOctobaConfigStoreCheckInstalled(t *testing.T) {
	crd := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]interface{}{"name": OctobaConfigCRDName},
	}}
	tests := []struct {
		name    string
		objects []runtime.Object
		wantErr []string
	}{
		{name: "installed", objects: []runtime.Object{crd}},
		{name: "missing", wantErr: []string{"OctobaConfig", "CRD", OctobaConfigCRDName}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), tt.objects...)

			err := NewOctobaConfigStore(client).CheckInstalled(context.Background())

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("CheckInstalled() error = nil, want %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckInstalled() error = %v", err)
			}
		})
	}
}

func TestOctobaConfigStoreWriteWithoutApplyPreservesBothErrors(t *testing.T) {
	object := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": OctobaConfigAPIVersion,
		"kind":       OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":      "zon-orders-1a2b3c4d",
			"namespace": "orders",
		},
	}}
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	applyErr := errors.New("server-side apply failed")
	getErr := errors.New("get existing resource failed")
	dynamicClient.PrependReactor("get", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, getErr
	})
	store := NewOctobaConfigStore(dynamicClient)
	resource := store.Dynamic.Resource(octobaConfigResource).Namespace("orders")

	_, err := store.writeWithoutApply(context.Background(), resource, object, applyErr)
	if err == nil {
		t.Fatal("writeWithoutApply() error = nil, want both errors")
	}
	if !errors.Is(err, applyErr) {
		t.Errorf("error = %q, want it to wrap the apply error", err)
	}
	if !errors.Is(err, getErr) {
		t.Errorf("error = %q, want it to wrap the get error", err)
	}
}

func TestOctobaConfigStoreApplySkipsFallbackForIneligibleError(t *testing.T) {
	tests := []struct {
		name     string
		applyErr error
		cancel   bool
	}{
		{
			name:     "forbidden",
			applyErr: apierrors.NewForbidden(octobaConfigResource.GroupResource(), "config", errors.New("denied")),
		},
		{
			name:     "invalid",
			applyErr: apierrors.NewInvalid(schema.GroupKind{Group: "octoba.io", Kind: "OctobaConfig"}, "config", nil),
		},
		{
			name: "context done",
			applyErr: apierrors.NewMethodNotSupported(
				octobaConfigResource.GroupResource(),
				"apply",
			),
			cancel: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			client.PrependReactor("patch", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, tt.applyErr
			})
			ctx := context.Background()
			if tt.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			_, err := NewOctobaConfigStore(client).Apply(ctx, &OctobaConfig{
				ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "orders"},
			})
			if err == nil {
				t.Fatal("Apply() error = nil, want the apply error")
			}
			got := make([]string, 0, len(client.Actions()))
			for _, action := range client.Actions() {
				got = append(got, action.GetVerb())
			}
			if want := []string{"patch"}; !octobaApplyEqualStrings(got, want) {
				t.Errorf("actions = %v, want %v", got, want)
			}
		})
	}
}

func TestOctobaConfigStoreApplyFallsBackWhenApplyUnsupported(t *testing.T) {
	tests := []struct {
		name     string
		applyErr error
	}{
		{
			name: "method not supported",
			applyErr: apierrors.NewMethodNotSupported(
				octobaConfigResource.GroupResource(),
				"apply",
			),
		},
		{
			name: "not acceptable",
			applyErr: &apierrors.StatusError{ErrStatus: metav1.Status{
				Status: metav1.StatusFailure,
				Reason: metav1.StatusReasonNotAcceptable,
				Code:   406,
			}},
		},
		{
			name: "unsupported media type",
			applyErr: &apierrors.StatusError{ErrStatus: metav1.Status{
				Status: metav1.StatusFailure,
				Reason: metav1.StatusReasonUnsupportedMediaType,
				Code:   415,
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			client.PrependReactor("patch", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, tt.applyErr
			})

			applied, err := NewOctobaConfigStore(client).Apply(context.Background(), &OctobaConfig{
				ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "orders"},
			})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if applied.Name != "config" || applied.Namespace != "orders" {
				t.Errorf("applied resource = %s/%s, want orders/config", applied.Namespace, applied.Name)
			}
			got := make([]string, 0, len(client.Actions()))
			for _, action := range client.Actions() {
				got = append(got, action.GetVerb())
			}
			if want := []string{"patch", "get", "create"}; !octobaApplyEqualStrings(got, want) {
				t.Errorf("actions = %v, want %v", got, want)
			}
		})
	}
}

func TestOctobaConfigStoreApplyFallbackPreservesUnmanagedMetadata(t *testing.T) {
	ctx := context.Background()
	name := "zon-orders-1a2b3c4d"
	owner := metav1.OwnerReference{
		APIVersion: OctobaConfigAPIVersion,
		Kind:       OctobaConfigKind,
		Name:       "owner",
		UID:        "owner-uid",
	}
	existing := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": OctobaConfigAPIVersion,
		"kind":       OctobaConfigKind,
		"metadata": map[string]interface{}{
			"name":            name,
			"namespace":       "orders",
			"resourceVersion": "7",
			"labels": map[string]interface{}{
				ManagedByLabel:      "old",
				"example.com/extra": "keep",
			},
			"annotations": map[string]interface{}{
				RepositoryAnnotation:        "repo/old",
				"external.example.com/note": "keep",
			},
			"finalizers": []interface{}{"external.example.com/cleanup"},
			"ownerReferences": []interface{}{
				map[string]interface{}{
					"apiVersion": owner.APIVersion,
					"kind":       owner.Kind,
					"name":       owner.Name,
					"uid":        string(owner.UID),
				},
			},
		},
		"spec": map[string]interface{}{
			"octobaNamespace": "old",
			"model":           "old-model",
		},
		"status": map[string]interface{}{
			"observedGeneration": int64(2),
			"conditions": []interface{}{
				map[string]interface{}{
					"type":               "Ready",
					"status":             "True",
					"reason":             "Reconciled",
					"observedGeneration": int64(2),
				},
			},
		},
	}}
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), existing)
	fallbacks := 0
	dynamicClient.PrependReactor("patch", "octobaconfigs", func(ktesting.Action) (bool, runtime.Object, error) {
		fallbacks++
		return true, nil, apierrors.NewMethodNotSupported(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			"apply",
		)
	})
	store := NewOctobaConfigStore(dynamicClient)

	desired := &OctobaConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "orders",
			Labels: map[string]string{
				ManagedByLabel: managedByValue,
				InstanceLabel:  "new",
			},
			Annotations: map[string]string{
				RepositoryAnnotation: "repo/new",
			},
		},
		Spec: OctobaConfigSpec{OctobaNamespace: "octoba"},
	}

	applied, err := store.Apply(ctx, desired)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if fallbacks != 1 {
		t.Errorf("apply fallbacks = %d, want 1", fallbacks)
	}
	if applied.Status.ObservedGeneration != 2 {
		t.Errorf("applied status observedGeneration = %d, want 2", applied.Status.ObservedGeneration)
	}

	stored, err := dynamicClient.Resource(octobaConfigResource).Namespace("orders").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get stored OctobaConfig: %v", err)
	}
	cfg, err := octobaConfigFromUnstructured(stored)
	if err != nil {
		t.Fatalf("decode stored OctobaConfig: %v", err)
	}
	wantLabels := map[string]string{
		ManagedByLabel:      managedByValue,
		InstanceLabel:       "new",
		"example.com/extra": "keep",
	}
	if !reflect.DeepEqual(cfg.Labels, wantLabels) {
		t.Errorf("labels = %v, want %v", cfg.Labels, wantLabels)
	}
	wantAnnotations := map[string]string{
		RepositoryAnnotation:        "repo/new",
		"external.example.com/note": "keep",
	}
	if !reflect.DeepEqual(cfg.Annotations, wantAnnotations) {
		t.Errorf("annotations = %v, want %v", cfg.Annotations, wantAnnotations)
	}
	if !reflect.DeepEqual(cfg.Finalizers, []string{"external.example.com/cleanup"}) {
		t.Errorf("finalizers = %v, want external.example.com/cleanup", cfg.Finalizers)
	}
	if !reflect.DeepEqual(cfg.OwnerReferences, []metav1.OwnerReference{owner}) {
		t.Errorf("ownerReferences = %+v, want %+v", cfg.OwnerReferences, owner)
	}
	if cfg.Spec.OctobaNamespace != "octoba" {
		t.Errorf("spec.octobaNamespace = %q, want octoba", cfg.Spec.OctobaNamespace)
	}
	if cfg.Spec.Model != "" {
		t.Errorf("spec.model = %q, want removed", cfg.Spec.Model)
	}
	if cfg.Status.ObservedGeneration != 2 {
		t.Errorf("status observedGeneration = %d, want 2", cfg.Status.ObservedGeneration)
	}
}

func octobaApplyClusterConfig(namespaces ...string) *ClusterConfig {
	return &ClusterConfig{RepoNamespaces: namespaces}
}

func assertOctobaApplySecrets(t *testing.T, client *fake.Clientset, namespace string, want []string) {
	t.Helper()

	secrets, err := client.CoreV1().Secrets(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list Secrets: %v", err)
	}
	names := make([]string, 0, len(secrets.Items))
	for _, secret := range secrets.Items {
		names = append(names, secret.Name)
	}
	sort.Strings(names)
	sort.Strings(want)
	if !reflect.DeepEqual(names, want) {
		t.Errorf("Secrets = %v, want %v", names, want)
	}
}

func octobaApplyNATSSecret(namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: namespace},
	}
}

type octobaApplyRecordingStore struct {
	client             *fake.Clientset
	configs            map[string]*OctobaConfig
	statuses           []*OctobaConfig
	applied            *OctobaConfig
	events             []string
	secretNamesAtApply []string
	applyGeneration    int64
	gets               int
	blockGet           bool
}

func (s *octobaApplyRecordingStore) CheckInstalled(context.Context) error {
	return nil
}

func (s *octobaApplyRecordingStore) Apply(ctx context.Context, cfg *OctobaConfig) (*OctobaConfig, error) {
	s.events = append(s.events, "apply")
	s.applied = cfg
	secrets, err := s.client.CoreV1().Secrets(cfg.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, secret := range secrets.Items {
		s.secretNamesAtApply = append(s.secretNamesAtApply, secret.Name)
	}
	generation := cfg.Generation
	if s.applyGeneration > 0 {
		generation = s.applyGeneration
	}
	if generation == 0 {
		generation = 1
	}
	applied := copyOctobaApplyConfig(cfg)
	applied.Generation = generation
	return applied, nil
}

func (s *octobaApplyRecordingStore) Get(ctx context.Context, namespace, name string) (*OctobaConfig, error) {
	s.events = append(s.events, "get")
	s.gets++
	if s.blockGet {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if len(s.statuses) > 0 {
		status := s.statuses[0]
		if len(s.statuses) > 1 {
			s.statuses = s.statuses[1:]
		}
		return copyOctobaApplyConfig(status), nil
	}
	if cfg, ok := s.configs[namespace+"/"+name]; ok {
		return copyOctobaApplyConfig(cfg), nil
	}
	applied := copyOctobaApplyConfig(s.applied)
	applied.Generation = 1
	applied.Status = OctobaConfigStatus{
		ObservedGeneration: 1,
		Conditions: []OctobaCondition{{
			Type:   "Ready",
			Status: "True",
			Reason: "Reconciled",
		}},
	}
	return applied, nil
}

func octobaApplyReadyStatus(name, namespace string, generation int64, status, reason string) *OctobaConfig {
	return &OctobaConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:       name,
			Namespace:  namespace,
			Generation: generation,
		},
		Status: OctobaConfigStatus{
			ObservedGeneration: generation,
			Conditions: []OctobaCondition{{
				Type:   "Ready",
				Status: status,
				Reason: reason,
			}},
		},
	}
}

func copyOctobaApplyConfig(cfg *OctobaConfig) *OctobaConfig {
	if cfg == nil {
		return nil
	}
	copied := *cfg
	copied.ObjectMeta = *cfg.ObjectMeta.DeepCopy()
	copied.Status.Conditions = append([]OctobaCondition(nil), cfg.Status.Conditions...)
	return &copied
}

func octobaApplyEqualStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
