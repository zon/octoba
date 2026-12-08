package controller

import (
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRenderResourcesBuildsTemplatesAndWorkConfigMaps(t *testing.T) {
	cfg := testConfig()
	cluster := testCluster()

	rendered, err := RenderResources(cfg, cluster)
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	if len(rendered.WorkflowTemplates) != 2 {
		t.Fatalf("WorkflowTemplates = %d, want 2", len(rendered.WorkflowTemplates))
	}
	if len(rendered.WorkConfigMaps) != 2 {
		t.Fatalf("Work ConfigMaps = %d, want 2", len(rendered.WorkConfigMaps))
	}

	prompt := rendered.WorkflowTemplates[0]
	if prompt.Name != "orders-created" || prompt.Namespace != "orders" {
		t.Errorf("prompt template = %s/%s, want orders/orders-created", prompt.Namespace, prompt.Name)
	}
	assertLabels(t, prompt.Labels)
	assertAnnotations(t, prompt.Annotations)
	assertOwnerReference(t, prompt.OwnerReferences, cfg)
	if got := prompt.Spec.Templates[0].Container.Image; got != "ghcr.io/zon/octoba:1.2.3" {
		t.Errorf("prompt image = %q, want repository image", got)
	}
	if got := *prompt.Spec.TTLStrategy.SecondsAfterCompletion; got != 3600 {
		t.Errorf("prompt TTL = %d, want 3600", got)
	}
	if prompt.Spec.Synchronization == nil || prompt.Spec.Synchronization.Mutexes[0].Name != "orders" {
		t.Errorf("prompt mutex = %+v, want orders", prompt.Spec.Synchronization)
	}
	if got := prompt.Spec.Templates[0].RetryStrategy.Limit.IntValue(); got != 2 {
		t.Errorf("prompt retry limit = %d, want 2", got)
	}
	assertVolume(t, prompt.Spec.Templates[0].Volumes, "nats", apply.NATSSecretName)
	assertVolume(t, prompt.Spec.Templates[0].Volumes, "git", apply.GitSecretName)
	assertVolume(t, prompt.Spec.Templates[0].Volumes, "opencode", "orders-opencode")
	assertVolume(t, prompt.Spec.Templates[0].Volumes, "shared", "shared")
	assertVolume(t, prompt.Spec.Templates[0].Volumes, "workflow-secret", "workflow-secret")

	promptWork := rendered.WorkConfigMaps[0]
	if promptWork.Name != "orders-created-work" || promptWork.Namespace != "orders" {
		t.Errorf("prompt work ConfigMap = %s/%s, want orders/orders-created-work", promptWork.Namespace, promptWork.Name)
	}
	if promptWork.Labels[apply.ComponentLabel] != apply.WorkComponent {
		t.Errorf("work ConfigMap component = %q, want %q", promptWork.Labels[apply.ComponentLabel], apply.WorkComponent)
	}
	assertLabels(t, promptWork.Labels)
	assertAnnotations(t, promptWork.Annotations)
	assertOwnerReference(t, promptWork.OwnerReferences, cfg)

	promptWorkConfig := readWorkConfig(t, promptWork)
	if !equalStrings(promptWorkConfig.Command, []string{"opencode", "run"}) {
		t.Errorf("prompt command = %v", promptWorkConfig.Command)
	}
	if !equalStrings(promptWorkConfig.Args, []string{"--model", "anthropic/claude-sonnet", "do the work"}) {
		t.Errorf("prompt args = %v", promptWorkConfig.Args)
	}
	if promptWorkConfig.Attempts != 3 {
		t.Errorf("prompt attempts = %d, want 3", promptWorkConfig.Attempts)
	}
	if !equalStrings(repoURIs(promptWorkConfig.Repos), []string{"github.com/zon/orders"}) {
		t.Errorf("prompt repos = %+v", promptWorkConfig.Repos)
	}
	if len(promptWorkConfig.Out) != 1 || promptWorkConfig.Out[0].Subject != "orders.done" {
		t.Errorf("prompt outputs = %+v", promptWorkConfig.Out)
	}

	command := rendered.WorkflowTemplates[1]
	if command.Name != "orders-manual" {
		t.Errorf("command template name = %q, want orders-manual", command.Name)
	}
	if got := command.Spec.Templates[0].Container.Image; got != "ghcr.io/zon/worker:v2" {
		t.Errorf("command image = %q, want workflow image override", got)
	}
	if got := *command.Spec.TTLStrategy.SecondsAfterCompletion; got != 24*3600 {
		t.Errorf("command TTL = %d, want cluster TTL", got)
	}
	if command.Spec.Synchronization != nil {
		t.Errorf("command mutex = %+v, want none", command.Spec.Synchronization)
	}
	if got := command.Spec.Templates[0].RetryStrategy.Limit.IntValue(); got != 4 {
		t.Errorf("command retry limit = %d, want 4", got)
	}
	if got := command.Spec.Templates[0].Container.Image; got != "ghcr.io/zon/worker:v2" {
		t.Errorf("command image = %q", got)
	}

	commandWork := rendered.WorkConfigMaps[1]
	commandWorkConfig := readWorkConfig(t, commandWork)
	if !equalStrings(commandWorkConfig.Command, []string{"./run.sh"}) {
		t.Errorf("command = %v", commandWorkConfig.Command)
	}
	if !equalStrings(commandWorkConfig.Args, []string{"one"}) {
		t.Errorf("command args = %v", commandWorkConfig.Args)
	}
	if commandWorkConfig.Attempts != 5 {
		t.Errorf("command attempts = %d, want 5", commandWorkConfig.Attempts)
	}
}

func TestRenderResourcesUsesRootDefaults(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Workflows = []apply.OctobaWorkflow{{
		Name:     "orders-default",
		Subjects: []string{"orders.default"},
		Command:  []string{"run"},
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	template := rendered.WorkflowTemplates[0]
	if got := template.Spec.Templates[0].Container.Image; got != "ghcr.io/zon/octoba:1.2.3" {
		t.Errorf("default image = %q, want root image", got)
	}
	if got := template.Spec.Templates[0].RetryStrategy.Limit.IntValue(); got != 0 {
		t.Errorf("default retry limit = %d, want 0 without a converted dead letter", got)
	}
	if got := *template.Spec.TTLStrategy.SecondsAfterCompletion; got != 24*3600 {
		t.Errorf("default TTL = %d, want cluster TTL", got)
	}
	assertVolume(t, template.Spec.Templates[0].Volumes, "shared", "shared")
}

func TestRenderResourcesDoesNotMountOpenCodeWithoutSecret(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.OpenCodeSecret = ""

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	for _, volume := range rendered.WorkflowTemplates[0].Spec.Templates[0].Volumes {
		if volume.Name == openCodeVolumeName {
			t.Fatalf("rendered OpenCode volume without an openCodeSecret")
		}
	}
}

func TestRenderResourcesRejectsInvalidTTL(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Workflows[0].TTL = "not-a-duration"

	if _, err := RenderResources(cfg, testCluster()); err == nil {
		t.Fatal("RenderResources() error = nil, want invalid TTL")
	}
}

func TestRenderResourcesRequiresWorkflowName(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Workflows[0].Name = ""

	if _, err := RenderResources(cfg, testCluster()); err == nil {
		t.Fatal("RenderResources() error = nil, want missing name")
	}
}

func testConfig() *apply.OctobaConfig {
	return &apply.OctobaConfig{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apply.OctobaConfigAPIVersion,
			Kind:       apply.OctobaConfigKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "github.com-zon-orders",
			Namespace: "orders",
			UID:       "config-uid",
			Labels: map[string]string{
				apply.ManagedByLabel: ManagedByValue,
				apply.PartOfLabel:    "github.com/zon/orders",
				apply.InstanceLabel:  "config",
			},
			Annotations: map[string]string{
				apply.RepositoryAnnotation: "github.com/zon/orders",
			},
		},
		Spec: apply.OctobaConfigSpec{
			OctobaNamespace: "octoba",
			Image: &config.Image{
				Repository: "ghcr.io/zon/octoba",
				Tag:        "1.2.3",
			},
			Model:          "anthropic/claude-sonnet",
			DeadLetter:     &config.DeadLetter{Subject: "orders.failed", Attempts: 3},
			OpenCodeSecret: "orders-opencode",
			Secrets:        []config.Secret{{Name: "shared", DestDir: "/etc/octoba/secrets/shared"}},
			Repos:          []config.Repo{{URI: "github.com/zon/orders", Dir: "orders", WorkingDir: true}},
			Workflows: []apply.OctobaWorkflow{
				{
					Name:       "orders-created",
					Subjects:   []string{"orders.created"},
					Prompt:     "do the work",
					DeadLetter: &config.DeadLetter{Subject: "orders.failed", Attempts: 3},
					TTL:        "1h",
					Mutex:      "orders",
					Out:        []config.Output{{Subject: "orders.done"}},
					Secrets: []config.Secret{
						{Name: "shared", DestDir: "/etc/octoba/secrets/shared"},
						{Name: "workflow-secret", DestFile: "/etc/octoba/workflow/key"},
					},
				},
				{
					Name:       "orders-manual",
					Subjects:   []string{"orders.manual"},
					Command:    []string{"./run.sh"},
					Args:       []string{"one"},
					Image:      &config.Image{Repository: "ghcr.io/zon/worker", Tag: "v2"},
					DeadLetter: &config.DeadLetter{Subject: "orders.failed", Attempts: 5},
				},
			},
		},
	}
}

func testCluster() *apply.ClusterConfig {
	return &apply.ClusterConfig{
		RepoNamespaces: []string{"orders"},
		NATS: apply.NATSConfig{
			URL:    "nats://nats.octoba.svc:4222",
			Stream: "octoba",
			Auth:   "basic",
		},
		Limits: apply.LimitsConfig{
			NATSPayload:      "1M",
			DispatchAttempts: 5,
			DispatchTimeout:  "1h",
			WorkflowTTL:      "24h",
		},
	}
}

func assertLabels(t *testing.T, labels map[string]string) {
	t.Helper()
	want := map[string]string{
		apply.ManagedByLabel: ManagedByValue,
		apply.PartOfLabel:    "github.com/zon/orders",
		apply.InstanceLabel:  "config",
	}
	for key, value := range want {
		if labels[key] != value {
			t.Errorf("label %q = %q, want %q", key, labels[key], value)
		}
	}
}

func assertAnnotations(t *testing.T, annotations map[string]string) {
	t.Helper()
	if got := annotations[apply.RepositoryAnnotation]; got != "github.com/zon/orders" {
		t.Errorf("repository annotation = %q, want github.com/zon/orders", got)
	}
}

func assertOwnerReference(t *testing.T, references []metav1.OwnerReference, cfg *apply.OctobaConfig) {
	t.Helper()
	if len(references) != 1 {
		t.Fatalf("owner references = %d, want 1", len(references))
	}
	reference := references[0]
	if reference.APIVersion != apply.OctobaConfigAPIVersion ||
		reference.Kind != apply.OctobaConfigKind ||
		reference.Name != cfg.Name ||
		reference.UID != cfg.UID {
		t.Errorf("owner reference = %+v, want %s/%s %s", reference, apply.OctobaConfigAPIVersion, apply.OctobaConfigKind, cfg.Name)
	}
	if reference.Controller == nil || !*reference.Controller {
		t.Error("owner reference is not a controller reference")
	}
}

func assertVolume(t *testing.T, volumes []corev1.Volume, name, secret string) {
	t.Helper()
	for _, volume := range volumes {
		if volume.Name != name {
			continue
		}
		if volume.Secret == nil || volume.Secret.SecretName != secret {
			t.Errorf("volume %q secret = %+v, want %q", name, volume.Secret, secret)
		}
		return
	}
	t.Errorf("missing volume %q", name)
}

func readWorkConfig(t *testing.T, configMap *corev1.ConfigMap) apply.WorkConfig {
	t.Helper()
	data, ok := configMap.Data[apply.WorkConfigMapKey]
	if !ok {
		t.Fatalf("work ConfigMap %q missing %q", configMap.Name, apply.WorkConfigMapKey)
	}
	var work apply.WorkConfig
	if err := yaml.Unmarshal([]byte(data), &work); err != nil {
		t.Fatalf("parse work ConfigMap %q: %v", configMap.Name, err)
	}
	return work
}

func repoURIs(repos []config.Repo) []string {
	uris := make([]string, 0, len(repos))
	for _, repo := range repos {
		uris = append(uris, repo.URI)
	}
	return uris
}

func equalStrings(left, right []string) bool {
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
