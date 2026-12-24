package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRenderWorkflowTemplate(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
  tag: 1.0.0
deadLetter:
  subject: orders.failed
  attempts: 3
triggers:
  orders.created:
    command: [run, --mode, fast]
    args: ["{{body.order}}"]
    ttl: 24h
    out:
      - review.created
`)

	workflow := cfg.Triggers["orders.created"]
	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		workflow,
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		false,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	if template.APIVersion != WorkflowTemplateAPIVersion || template.Kind != WorkflowTemplateKind {
		t.Errorf("type = %s %s, want %s %s", template.APIVersion, template.Kind, WorkflowTemplateAPIVersion, WorkflowTemplateKind)
	}
	if template.Name != workflow.Name {
		t.Errorf("Name = %q, want %q", template.Name, workflow.Name)
	}
	if template.Namespace != cfg.Namespace {
		t.Errorf("Namespace = %q, want %q", template.Namespace, cfg.Namespace)
	}
	if template.Spec.Entrypoint != "main" {
		t.Errorf("entrypoint = %q, want main", template.Spec.Entrypoint)
	}
	assertApplyIdentity(t, template.Labels, template.Annotations, cfg.Name)

	if template.Spec.TTLStrategy == nil || template.Spec.TTLStrategy.SecondsAfterCompletion == nil {
		t.Fatal("TTLStrategy is missing")
	}
	if got := *template.Spec.TTLStrategy.SecondsAfterCompletion; got != 86400 {
		t.Errorf("ttlStrategy.secondsAfterCompletion = %d, want 86400", got)
	}

	if len(template.Spec.Templates) != 1 {
		t.Fatalf("got %d templates, want 1", len(template.Spec.Templates))
	}
	step := template.Spec.Templates[0]
	if step.RetryStrategy == nil {
		t.Fatal("RetryStrategy is missing")
	}
	if got := step.RetryStrategy.Limit.IntValue(); got != 2 {
		t.Errorf("retry limit = %d, want 2", got)
	}
	if step.RetryStrategy.RetryPolicy != "OnFailure" {
		t.Errorf("retryPolicy = %q, want OnFailure", step.RetryStrategy.RetryPolicy)
	}
	if step.RetryStrategy.Expression != "asInt(lastRetry.exitCode) != 3" {
		t.Errorf("retry expression = %q", step.RetryStrategy.Expression)
	}

	if hasInitContainer(t, template) {
		t.Error("WorkflowTemplate has an init container, want none")
	}
	if step.Container == nil {
		t.Fatal("work container is missing")
	}
	if got := step.Container.Image; got != "ghcr.io/zon/work:1.0.0" {
		t.Errorf("work container image = %q, want ghcr.io/zon/work:1.0.0", got)
	}
	if got := strings.Join(step.Container.Command, " "); got != "octoba work" {
		t.Errorf("work container command = %q, want octoba work", got)
	}
	if hasMount(step.Container, "octoba", "/octoba") {
		t.Errorf("work container mounts = %v, want no init container volume", step.Container.VolumeMounts)
	}
	if !hasVolume(step.Volumes, "work", cfg.Namespace, workflow.Name+"-work") {
		t.Errorf("work ConfigMap volume = %v, want %q", step.Volumes, workflow.Name+"-work")
	}
	if !hasSecretVolume(step.Volumes, "nats", NATSSecretName) {
		t.Errorf("NATS Secret volume = %v, want %q", step.Volumes, NATSSecretName)
	}
	if !hasMount(step.Container, "work", "/etc/octoba/work.yaml") {
		t.Errorf("work container mounts = %v, want the work ConfigMap at /etc/octoba/work.yaml", step.Container.VolumeMounts)
	}
	if !hasMount(step.Container, "nats", "/etc/octoba/nats") {
		t.Errorf("work container mounts = %v, want the copied Secret", step.Container.VolumeMounts)
	}
	if !hasEmptyDirVolume(step.Volumes, "workspace") {
		t.Errorf("volumes = %v, want an emptyDir for the workspace", step.Volumes)
	}
	if !hasMount(step.Container, "workspace", "/workspace") {
		t.Errorf("work container mounts = %v, want the workspace emptyDir at /workspace", step.Container.VolumeMounts)
	}
	if hasSecretVolume(step.Volumes, "git", GitSecretName) {
		t.Errorf("volumes = %v, want no git Secret without repos", step.Volumes)
	}
	if !hasEnv(step.Container, "NATS_URL", "nats://nats.octoba.svc:4222") {
		t.Errorf("work container environment = %v", step.Container.Env)
	}
	if !hasEnv(step.Container, "NATS_SECRET", NATSSecretName) {
		t.Errorf("work container NATS Secret = %v, want %q", step.Container.Env, NATSSecretName)
	}
	if template.Spec.Synchronization != nil {
		t.Errorf("synchronization = %#v, want none", template.Spec.Synchronization)
	}
}

func TestRenderWorkflowTemplateMutex(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
    mutex: orders-deploy
`)

	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		cfg.Triggers["orders.created"],
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		false,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	data, err := json.Marshal(template)
	if err != nil {
		t.Fatalf("marshal WorkflowTemplate: %v", err)
	}
	var rendered struct {
		Spec struct {
			Synchronization struct {
				Mutexes []struct {
					Name string `json:"name"`
				} `json:"mutexes"`
			} `json:"synchronization"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(data, &rendered); err != nil {
		t.Fatalf("unmarshal WorkflowTemplate: %v", err)
	}

	mutexes := rendered.Spec.Synchronization.Mutexes
	if len(mutexes) != 1 || mutexes[0].Name != "orders-deploy" {
		t.Errorf("synchronization.mutexes = %#v, want orders-deploy", mutexes)
	}
}

func TestRenderWorkflowTemplateMountsGitCredentials(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
`)

	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		cfg.Triggers["orders.created"],
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		false,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	step := template.Spec.Templates[0]
	if !hasSecretVolume(step.Volumes, "git", GitSecretName) {
		t.Errorf("volumes = %v, want the %q Secret", step.Volumes, GitSecretName)
	}
	if !hasMount(step.Container, "git", "/etc/octoba/git") {
		t.Errorf("work container mounts = %v, want the git Secret at /etc/octoba/git", step.Container.VolumeMounts)
	}
}

func TestRenderWorkflowResourcesMountsOpenCode(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    prompt: review the order
  orders.shipped:
    command: [ship]
`)

	resources, err := RenderWorkflowResources(
		cfg,
		renderTestIdentity(),
		renderTestClusterConfig(),
	)
	if err != nil {
		t.Fatalf("RenderWorkflowResources() error = %v", err)
	}

	secretName := RenderOpenCodeSecretName(renderTestIdentity().Identifier, cfg.Name)
	for _, template := range resources.WorkflowTemplates {
		step := template.Spec.Templates[0]
		volume := findSecretVolume(step.Volumes, secretName)
		if volume == nil {
			t.Fatalf("WorkflowTemplate %q volumes = %v, want the OpenCode Secret %q", template.Name, step.Volumes, secretName)
		}

		mount := findMount(step.Container, "/etc/opencode/opencode.json")
		if mount == nil {
			t.Fatalf("WorkflowTemplate %q mounts = %v, want the OpenCode Secret", template.Name, step.Container.VolumeMounts)
		}
		if mount.Name != volume.Name {
			t.Errorf("mount name = %q, want the OpenCode volume name %q", mount.Name, volume.Name)
		}
		if mount.SubPath != OpenCodeConfigKey {
			t.Errorf("mount subPath = %q, want %q", mount.SubPath, OpenCodeConfigKey)
		}
		if !mount.ReadOnly {
			t.Errorf("mount %+v is not read-only", mount)
		}
	}
}

func TestRenderWorkflowResourcesOmitsOpenCodeWithoutModel(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    prompt: review the order
  orders.shipped:
    command: [ship]
`)

	resources, err := RenderWorkflowResources(
		cfg,
		renderTestIdentity(),
		renderTestClusterConfig(),
	)
	if err != nil {
		t.Fatalf("RenderWorkflowResources() error = %v", err)
	}

	secretName := RenderOpenCodeSecretName(renderTestIdentity().Identifier, cfg.Name)
	for _, template := range resources.WorkflowTemplates {
		step := template.Spec.Templates[0]
		if findSecretVolume(step.Volumes, secretName) != nil {
			t.Errorf("WorkflowTemplate %q volumes = %v, want no OpenCode Secret", template.Name, step.Volumes)
		}
		if findMount(step.Container, "/etc/opencode/opencode.json") != nil {
			t.Errorf("WorkflowTemplate %q mounts = %v, want no OpenCode mount", template.Name, step.Container.VolumeMounts)
		}
	}
}

func TestRenderWorkflowTemplateMountsSecrets(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
secrets:
  - name: shared
    destDir: /run/shared
  - name: default-token
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destFile: /run/secrets/token
`)

	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		cfg.Triggers["orders.created"],
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		false,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	step := template.Spec.Templates[0]
	tests := []struct {
		secret  string
		path    string
		subPath string
	}{
		{secret: "shared", path: "/run/shared"},
		{secret: "default-token", path: "/etc/octoba/secrets/default-token"},
		{secret: "orders-token", path: "/run/secrets/token", subPath: "token"},
	}

	for _, tt := range tests {
		t.Run(tt.secret, func(t *testing.T) {
			volume := findSecretVolume(step.Volumes, tt.secret)
			if volume == nil {
				t.Fatalf("volumes = %v, want a volume for Secret %q", step.Volumes, tt.secret)
			}

			mount := findMount(step.Container, tt.path)
			if mount == nil {
				t.Fatalf("mounts = %v, want Secret %q at %q", step.Container.VolumeMounts, tt.secret, tt.path)
			}
			if mount.Name != volume.Name {
				t.Errorf("mount name = %q, want the Secret volume name %q", mount.Name, volume.Name)
			}
			if !mount.ReadOnly {
				t.Errorf("mount %+v is not read-only", mount)
			}
			if mount.SubPath != tt.subPath {
				t.Errorf("mount subPath = %q, want %q", mount.SubPath, tt.subPath)
			}
		})
	}

	workflow := cfg.Triggers["orders.created"]
	configMap, err := RenderWorkConfigMap(cfg.Namespace, workflow, renderTestIdentity(), cfg.Name, workflowSchemas(cfg, workflow))
	if err != nil {
		t.Fatalf("RenderWorkConfigMap() error = %v", err)
	}
	var work map[string]interface{}
	if err := yaml.Unmarshal([]byte(configMap.Data[WorkConfigMapKey]), &work); err != nil {
		t.Fatalf("decode work ConfigMap: %v", err)
	}
	if _, ok := work["secrets"]; ok {
		t.Errorf("work ConfigMap data = %v, want no Secret data", work)
	}
}

func TestRenderWorkflowTemplateUsesUniqueSecretVolumeNames(t *testing.T) {
	longPrefix := strings.Repeat("a", 63)
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
model: anthropic/claude-sonnet-5-5
secrets:
  - name: work
  - name: nats
  - name: git
  - name: opencode
  - name: orders.token
  - name: orders-token
  - name: `+longPrefix+`x
  - name: `+longPrefix+`y
triggers:
  orders.created:
    command: [run]
`)

	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		cfg.Triggers["orders.created"],
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		true,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	step := template.Spec.Templates[0]
	builtin := map[string]bool{
		"work": true, "nats": true, "git": true, "opencode": true,
		"inputs": true, "outputs": true, "workspace": true,
	}
	names := make(map[string]string)

	for _, secret := range cfg.Secrets {
		volume := findSecretVolume(step.Volumes, secret.Name)
		if volume == nil {
			t.Fatalf("volumes = %v, want a volume for Secret %q", step.Volumes, secret.Name)
		}
		if builtin[volume.Name] {
			t.Errorf("Secret %q uses built-in volume name %q", secret.Name, volume.Name)
		}
		if len(volume.Name) > maxNameLength {
			t.Errorf("Secret %q volume name = %q, length %d, want at most %d", secret.Name, volume.Name, len(volume.Name), maxNameLength)
		}
		if previous, ok := names[volume.Name]; ok {
			t.Errorf("Secrets %q and %q share volume name %q", previous, secret.Name, volume.Name)
		}
		names[volume.Name] = secret.Name
	}
}

func TestRenderWorkflowTemplateWithoutDeadLetter(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
`)

	template, err := RenderWorkflowTemplate(
		cfg.Namespace,
		cfg.Triggers["orders.created"],
		renderTestIdentity(),
		cfg.Name,
		renderTestClusterConfig(),
		false,
	)
	if err != nil {
		t.Fatalf("RenderWorkflowTemplate() error = %v", err)
	}

	if got := template.Spec.Templates[0].RetryStrategy.Limit.IntValue(); got != 0 {
		t.Errorf("retry limit = %d, want 0", got)
	}
	if got := *template.Spec.TTLStrategy.SecondsAfterCompletion; got != int32((48 * time.Hour).Seconds()) {
		t.Errorf("ttlStrategy.secondsAfterCompletion = %d, want the cluster workflow TTL", got)
	}
}

func TestRenderWorkflowTemplateRejectsUnsupportedTTL(t *testing.T) {
	tests := []struct {
		name    string
		ttl     string
		wantErr string
	}{
		{name: "sub-second", ttl: "500ms", wantErr: "must be at least 1s"},
		{name: "exceeds int32 seconds", ttl: "1000000h", wantErr: "exceeds maximum supported duration"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
triggers:
  orders.created:
    command: [run]
    ttl: `+tt.ttl+`
`)
			_, err := RenderWorkflowTemplate(
				cfg.Namespace,
				cfg.Triggers["orders.created"],
				renderTestIdentity(),
				cfg.Name,
				renderTestClusterConfig(),
				false,
			)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("RenderWorkflowTemplate() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRenderWorkConfigMap(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
  - uri: gitlab.com/group/service.git
    dir: service
    branch: dev
    workingDir: true
  - uri: https://github.com/zon/other.git
    githubInstallationId: "7890"
deadLetter:
  subject: orders.failed
  attempts: 4
triggers:
  orders.created:
    command: [run, "{{subject}}"]
    args: ["{{body.order}}"]
    out:
      - subject: review.created
        env: REVIEW_PATH
        file: /tmp/review.json
        default: "{{body.review}}"
`)

	workflow := cfg.Triggers["orders.created"]
	configMap, err := RenderWorkConfigMap(cfg.Namespace, workflow, renderTestIdentity(), cfg.Name, workflowSchemas(cfg, workflow))
	if err != nil {
		t.Fatalf("RenderWorkConfigMap() error = %v", err)
	}

	if want := workflow.Name + "-work"; configMap.Name != want {
		t.Errorf("Name = %q, want %q", configMap.Name, want)
	}
	if configMap.Namespace != cfg.Namespace {
		t.Errorf("Namespace = %q, want %q", configMap.Namespace, cfg.Namespace)
	}
	if got := configMap.Labels[ComponentLabel]; got != WorkComponent {
		t.Errorf("component label = %q, want %q", got, WorkComponent)
	}
	assertApplyIdentity(t, configMap.Labels, configMap.Annotations, cfg.Name)

	var work struct {
		Command    []string      `yaml:"command"`
		Args       []string      `yaml:"args"`
		Repos      []config.Repo `yaml:"repos"`
		Attempts   int           `yaml:"attempts"`
		DeadLetter struct {
			Subject  string `yaml:"subject"`
			Attempts int    `yaml:"attempts"`
		} `yaml:"deadLetter"`
		Out []struct {
			Subject string `yaml:"subject"`
			Env     string `yaml:"env"`
			File    string `yaml:"file"`
			Default string `yaml:"default"`
		} `yaml:"out"`
	}
	data, ok := configMap.Data[WorkConfigMapKey]
	if !ok {
		t.Fatalf("Data has no %q key: %v", WorkConfigMapKey, configMap.Data)
	}
	if err := yaml.Unmarshal([]byte(data), &work); err != nil {
		t.Fatalf("decode %s: %v\n%s", WorkConfigMapKey, err, data)
	}

	if strings.Join(work.Command, " ") != `run {{subject}}` {
		t.Errorf("command = %v", work.Command)
	}
	if strings.Join(work.Args, " ") != `{{body.order}}` {
		t.Errorf("args = %v", work.Args)
	}
	wantRepos := []config.Repo{
		{URI: "github.com/zon/octoba", Dir: "octoba"},
		{URI: "gitlab.com/group/service.git", Dir: "service", Branch: "dev", WorkingDir: true},
		{URI: "https://github.com/zon/other.git", Dir: "other", GitHubInstallationID: "7890"},
	}
	if len(work.Repos) != len(wantRepos) {
		t.Fatalf("repos = %+v, want %+v", work.Repos, wantRepos)
	}
	for index, want := range wantRepos {
		got := work.Repos[index]
		if got.URI != want.URI || got.Dir != want.Dir || got.Branch != want.Branch || got.WorkingDir != want.WorkingDir || got.GitHubInstallationID != want.GitHubInstallationID {
			t.Errorf("repos[%d] = %+v, want %+v", index, got, want)
		}
	}
	if work.Attempts != 4 {
		t.Errorf("attempts = %d, want 4", work.Attempts)
	}
	if work.DeadLetter.Subject != "orders.failed" || work.DeadLetter.Attempts != 4 {
		t.Errorf("deadLetter = %+v", work.DeadLetter)
	}
	if len(work.Out) != 1 {
		t.Fatalf("got %d outputs, want 1", len(work.Out))
	}
	if work.Out[0].Subject != "review.created" || work.Out[0].Env != "REVIEW_PATH" || work.Out[0].File != "/tmp/review.json" || work.Out[0].Default != "{{body.review}}" {
		t.Errorf("output = %+v", work.Out[0])
	}
}

func TestRenderWorkflowResourcesIncludesOnlyReferencedSchemas(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
schemas:
  order:
    type: object
    properties:
      id:
        type: string
  invoice:
    type: object
  unused:
    type: object
triggers:
  orders.created:
    command: [run]
    input:
      schema: order
    out:
      - subject: orders.done
        schema: invoice
  orders.shipped:
    command: [ship]
`)

	resources, err := RenderWorkflowResources(cfg, renderTestIdentity(), renderTestClusterConfig())
	if err != nil {
		t.Fatalf("RenderWorkflowResources() error = %v", err)
	}

	workByWorkflow := make(map[string]WorkConfig, len(resources.WorkConfigMaps))
	for _, configMap := range resources.WorkConfigMaps {
		var work WorkConfig
		if err := yaml.Unmarshal([]byte(configMap.Data[WorkConfigMapKey]), &work); err != nil {
			t.Fatalf("decode work ConfigMap %q: %v", configMap.Name, err)
		}
		workByWorkflow[configMap.Name] = work
	}

	work := workByWorkflow[cfg.Triggers["orders.created"].Name+"-work"]
	if work.Input == nil || work.Input.Schema != "order" {
		t.Errorf("work input = %+v, want the order schema reference", work.Input)
	}
	if len(work.Schemas) != 2 {
		t.Fatalf("work schemas = %d, want order and invoice", len(work.Schemas))
	}
	if work.Schemas["order"]["type"] != "object" {
		t.Errorf("work order schema = %#v, want the stored document", work.Schemas["order"])
	}
	if _, ok := work.Schemas["invoice"]; !ok {
		t.Error("work schemas are missing the output schema")
	}
	if _, ok := work.Schemas["unused"]; ok {
		t.Error("work schemas include an unused schema")
	}

	other := workByWorkflow[cfg.Triggers["orders.shipped"].Name+"-work"]
	if len(other.Schemas) != 0 {
		t.Errorf("workflow without schemas has %d, want none", len(other.Schemas))
	}
}

func TestRenderWorkConfigMapCommand(t *testing.T) {
	tests := []struct {
		name        string
		contents    string
		wantCommand []string
		wantArgs    []string
		wantModel   string
	}{
		{
			name: "root model",
			contents: `
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    prompt: review the order
`,
			wantCommand: []string{"opencode", "run"},
			wantArgs:    []string{"--model", "anthropic/claude-sonnet-5-5", "review the order"},
			wantModel:   "anthropic/claude-sonnet-5-5",
		},
		{
			name: "workflow model overrides the root model",
			contents: `
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    model: openai/gpt-5
    prompt: review the order
`,
			wantCommand: []string{"opencode", "run"},
			wantArgs:    []string{"--model", "openai/gpt-5", "review the order"},
			wantModel:   "openai/gpt-5",
		},
		{
			name: "no model",
			contents: `
triggers:
  orders.created:
    prompt: review the order
`,
			wantCommand: []string{"opencode", "run"},
			wantArgs:    []string{"review the order"},
		},
		{
			name: "prompt keeps input mapping",
			contents: `
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    prompt: review order {{body.order.id}}
`,
			wantCommand: []string{"opencode", "run"},
			wantArgs:    []string{"--model", "anthropic/claude-sonnet-5-5", "review order {{body.order.id}}"},
			wantModel:   "anthropic/claude-sonnet-5-5",
		},
		{
			name: "command workflow is unchanged",
			contents: `
triggers:
  orders.created:
    command: [run, --mode, fast]
    args: ["{{body.order}}"]
`,
			wantCommand: []string{"run", "--mode", "fast"},
			wantArgs:    []string{"{{body.order}}"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
`+tt.contents)

			workflow := cfg.Triggers["orders.created"]
			configMap, err := RenderWorkConfigMap(cfg.Namespace, workflow, renderTestIdentity(), cfg.Name, workflowSchemas(cfg, workflow))
			if err != nil {
				t.Fatalf("RenderWorkConfigMap() error = %v", err)
			}
			var work WorkConfig
			if err := yaml.Unmarshal([]byte(configMap.Data[WorkConfigMapKey]), &work); err != nil {
				t.Fatalf("decode work ConfigMap: %v", err)
			}

			if !slices.Equal(work.Command, tt.wantCommand) {
				t.Errorf("command = %v, want %v", work.Command, tt.wantCommand)
			}
			if !slices.Equal(work.Args, tt.wantArgs) {
				t.Errorf("args = %v, want %v", work.Args, tt.wantArgs)
			}
			if work.Model != tt.wantModel {
				t.Errorf("model = %q, want %q", work.Model, tt.wantModel)
			}
		})
	}
}

func TestRenderRoleBinding(t *testing.T) {
	identity := renderTestIdentity()
	binding := RenderRoleBinding("orders", "octoba", identity, "orders")

	if got := binding.Name; got != "zon-orders-1a2b3c4d-orders-dispatcher" {
		t.Errorf("Name = %q", got)
	}
	if binding.Namespace != "orders" {
		t.Errorf("Namespace = %q, want orders", binding.Namespace)
	}
	assertApplyIdentity(t, binding.Labels, binding.Annotations, "orders")

	if binding.RoleRef.Name != "dispatcher" || binding.RoleRef.Kind != "ClusterRole" {
		t.Errorf("RoleRef = %+v", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 {
		t.Fatalf("got %d subjects, want 1", len(binding.Subjects))
	}
	subject := binding.Subjects[0]
	if subject.Name != "dispatcher" || subject.Namespace != "octoba" {
		t.Errorf("subject = %+v, want the dispatcher ServiceAccount in octoba", subject)
	}
}

func TestRenderWorkflowExecutorRoleBinding(t *testing.T) {
	identity := renderTestIdentity()
	binding := RenderWorkflowExecutorRoleBinding("orders", identity, "orders")

	if got := binding.Name; got != "zon-orders-1a2b3c4d-orders-executor" {
		t.Errorf("Name = %q", got)
	}
	if binding.Namespace != "orders" {
		t.Errorf("Namespace = %q, want orders", binding.Namespace)
	}
	assertApplyIdentity(t, binding.Labels, binding.Annotations, "orders")

	if binding.RoleRef.Name != "workflow" || binding.RoleRef.Kind != "ClusterRole" {
		t.Errorf("RoleRef = %+v", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 {
		t.Fatalf("got %d subjects, want 1", len(binding.Subjects))
	}
	subject := binding.Subjects[0]
	if subject.Name != "default" || subject.Namespace != "orders" {
		t.Errorf("subject = %+v, want the default ServiceAccount in orders", subject)
	}
}

func TestRenderSecretCopy(t *testing.T) {
	source := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "octoba"},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			"username": []byte("octoba"),
			"password": []byte("secret"),
			"ca.crt":   []byte("certificate"),
		},
	}

	copy := RenderSecretCopy("orders", renderTestIdentity(), "orders", source)

	if got := copy.Name; got != "zon-orders-1a2b3c4d-orders-nats" {
		t.Errorf("Name = %q", got)
	}
	if copy.Namespace != "orders" {
		t.Errorf("Namespace = %q, want orders", copy.Namespace)
	}
	if copy.Type != source.Type {
		t.Errorf("Type = %q, want %q", copy.Type, source.Type)
	}
	assertApplyIdentity(t, copy.Labels, copy.Annotations, "orders")

	for key, want := range source.Data {
		if got := string(copy.Data[key]); got != string(want) {
			t.Errorf("Data[%q] = %q, want %q", key, got, want)
		}
	}

	copy.Data["username"][0] = 'X'
	if got := string(source.Data["username"]); got != "octoba" {
		t.Errorf("source Data changed through the copy: %q", got)
	}
}

func TestRenderWorkflowTemplateRejectsMissingInputs(t *testing.T) {
	tests := []struct {
		name     string
		workflow *config.Workflow
		cluster  *ClusterConfig
		wantErr  string
	}{
		{name: "missing workflow", cluster: renderTestClusterConfig(), wantErr: "workflow"},
		{name: "missing cluster config", workflow: &config.Workflow{Name: "orders-created"}, wantErr: "cluster config"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := RenderWorkflowTemplate("orders", tt.workflow, renderTestIdentity(), "orders", tt.cluster)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRenderWorkflowResources(t *testing.T) {
	cfg := renderTestConfig(t, "orders", `
namespace: orders
image:
  repository: ghcr.io/zon/work
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
    name: orders-created
  orders.shipped:
    command: [ship]
    name: orders-shipped
`)

	resources, err := RenderWorkflowResources(
		cfg,
		renderTestIdentity(),
		renderTestClusterConfig(),
	)
	if err != nil {
		t.Fatalf("RenderWorkflowResources() error = %v", err)
	}

	if len(resources.WorkflowTemplates) != 2 {
		t.Errorf("got %d WorkflowTemplates, want 2", len(resources.WorkflowTemplates))
	}
	if len(resources.WorkConfigMaps) != 2 {
		t.Errorf("got %d work ConfigMaps, want 2", len(resources.WorkConfigMaps))
	}
	if len(resources.RoleBindings) != 0 {
		t.Errorf("got %d RoleBindings, want none", len(resources.RoleBindings))
	}
	if len(resources.Secrets) != 0 {
		t.Errorf("got %d Secret copies, want none", len(resources.Secrets))
	}
	for _, template := range resources.WorkflowTemplates {
		if !hasSecretVolume(template.Spec.Templates[0].Volumes, "nats", NATSSecretName) {
			t.Errorf("WorkflowTemplate %q does not mount the %q Secret", template.Name, NATSSecretName)
		}
		if !hasSecretVolume(template.Spec.Templates[0].Volumes, "git", GitSecretName) {
			t.Errorf("WorkflowTemplate %q does not mount the %q Secret", template.Name, GitSecretName)
		}
	}
	for _, configMap := range resources.WorkConfigMaps {
		var work WorkConfig
		if err := yaml.Unmarshal([]byte(configMap.Data[WorkConfigMapKey]), &work); err != nil {
			t.Fatalf("decode work ConfigMap %q: %v", configMap.Name, err)
		}
		if len(work.Repos) != 1 || work.Repos[0].URI != "github.com/zon/octoba" || work.Repos[0].Dir != "octoba" {
			t.Errorf("work ConfigMap %q repos = %+v, want the config repo list", configMap.Name, work.Repos)
		}
	}
}

func TestRepositoryResourceNames(t *testing.T) {
	tests := []struct {
		name       string
		identifier string
		config     string
		purpose    string
		want       string
	}{
		{
			name:       "short",
			identifier: "zon-orders-1a2b3c4d",
			config:     "orders",
			purpose:    "dispatcher",
			want:       "zon-orders-1a2b3c4d-orders-dispatcher",
		},
		{
			name:       "normalizes the config name",
			identifier: "zon-orders-1a2b3c4d",
			config:     "Orders_2026",
			purpose:    "nats",
			want:       "zon-orders-1a2b3c4d-orders-2026-nats",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := repositoryResourceName(tt.identifier, tt.config, tt.purpose); got != tt.want {
				t.Errorf("repositoryResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRepositoryResourceNamesFitAndDiffer(t *testing.T) {
	identifier := strings.Repeat("a", 63)
	first := RenderRoleBindingName(identifier, strings.Repeat("b", 63))
	second := RenderRoleBindingName(identifier, strings.Repeat("c", 63))

	for name, value := range map[string]string{"first": first, "second": second} {
		if len(value) > 63 {
			t.Errorf("%s name = %q, length %d, want at most 63", name, value, len(value))
		}
		if value != RenderRoleBindingName(identifier, strings.Repeat("b", 63)) && name == "first" {
			t.Errorf("name is not deterministic: %q", value)
		}
	}
	if first == second {
		t.Errorf("two config names produced the same resource name %q", first)
	}
}

func TestRenderWorkflowResourcesRejectsMissingInputs(t *testing.T) {
	tests := []struct {
		name    string
		config  *config.Config
		cluster *ClusterConfig
		secret  *corev1.Secret
		wantErr string
	}{
		{name: "missing config", wantErr: "config"},
		{name: "missing cluster config", config: &config.Config{}, wantErr: "cluster config"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := RenderWorkflowResources(tt.config, renderTestIdentity(), tt.cluster, tt.secret)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func renderTestConfig(t *testing.T, name, contents string) *config.Config {
	t.Helper()

	root := t.TempDir()
	path := filepath.Join(root, ".octoba", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}

	set, err := config.Load(root, config.WithWorkflowTTL(48*time.Hour))
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	if len(set.Configs) != 1 {
		t.Fatalf("got %d configs, want 1", len(set.Configs))
	}
	config := set.Configs[0]
	config.Name = name
	return config
}

func renderTestIdentity() repository.Identity {
	return repository.Identity{
		Identifier: "zon-orders-1a2b3c4d",
		Annotation: "github.com/zon/orders",
	}
}

func renderTestClusterConfig() *ClusterConfig {
	return &ClusterConfig{
		NATS: NATSConfig{
			URL:    "nats://nats.octoba.svc:4222",
			Secret: "nats",
			Auth:   "basic",
			Stream: "octoba",
		},
		Limits: LimitsConfig{
			NATSPayload:      "1Mi",
			DispatchAttempts: 5,
			DispatchTimeout:  "1h",
			WorkflowTTL:      "48h",
		},
	}
}

func assertApplyIdentity(t *testing.T, labels, annotations map[string]string, configName string) {
	t.Helper()

	if got := labels[ManagedByLabel]; got != managedByValue {
		t.Errorf("managed-by label = %q, want %q", got, managedByValue)
	}
	if got := labels[PartOfLabel]; got != renderTestIdentity().Identifier {
		t.Errorf("part-of label = %q, want %q", got, renderTestIdentity().Identifier)
	}
	if got := labels[InstanceLabel]; got != configName {
		t.Errorf("instance label = %q, want %q", got, configName)
	}
	want := renderTestIdentity()
	if got := annotations[RepositoryAnnotation]; got != want.Annotation {
		t.Errorf("repository annotation = %q, want %q", got, want.Annotation)
	}
}

func hasInitContainer(t *testing.T, template *WorkflowTemplate) bool {
	t.Helper()

	data, err := json.Marshal(template)
	if err != nil {
		t.Fatalf("marshal WorkflowTemplate: %v", err)
	}
	var rendered map[string]interface{}
	if err := json.Unmarshal(data, &rendered); err != nil {
		t.Fatalf("unmarshal WorkflowTemplate: %v", err)
	}
	spec, ok := rendered["spec"].(map[string]interface{})
	if !ok {
		return false
	}
	templates, ok := spec["templates"].([]interface{})
	if !ok {
		return false
	}
	for _, value := range templates {
		if _, ok := value.(map[string]interface{})["initContainers"]; ok {
			return true
		}
	}
	return false
}

func hasVolume(volumes []corev1.Volume, name, namespace, configMap string) bool {
	for _, volume := range volumes {
		if volume.Name != name || volume.ConfigMap == nil {
			continue
		}
		return volume.ConfigMap.Name == configMap
	}
	return false
}

func hasSecretVolume(volumes []corev1.Volume, name, secret string) bool {
	for _, volume := range volumes {
		if volume.Name != name || volume.Secret == nil {
			continue
		}
		return volume.Secret.SecretName == secret
	}
	return false
}

func findSecretVolume(volumes []corev1.Volume, secret string) *corev1.Volume {
	for index := range volumes {
		if volumes[index].Secret != nil && volumes[index].Secret.SecretName == secret {
			return &volumes[index]
		}
	}
	return nil
}

func findMount(container *corev1.Container, path string) *corev1.VolumeMount {
	for index := range container.VolumeMounts {
		if container.VolumeMounts[index].MountPath == path {
			return &container.VolumeMounts[index]
		}
	}
	return nil
}

func hasEmptyDirVolume(volumes []corev1.Volume, name string) bool {
	for _, volume := range volumes {
		if volume.Name == name && volume.EmptyDir != nil {
			return true
		}
	}
	return false
}

func hasMount(container *corev1.Container, name, path string) bool {
	for _, mount := range container.VolumeMounts {
		if mount.Name == name && mount.MountPath == path {
			return true
		}
	}
	return false
}

func hasEnv(container *corev1.Container, name, value string) bool {
	for _, variable := range container.Env {
		if variable.Name == name && variable.Value == value {
			return true
		}
	}
	return false
}
