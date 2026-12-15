package controller

import (
	"strings"
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	"go.yaml.in/yaml/v4"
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

func TestRenderResourcesBuildsScheduleResources(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:       "weekday-report",
		Cron:       "0 9 * * 1-5",
		Command:    []string{"./report.sh"},
		Args:       []string{"daily"},
		DeadLetter: &config.DeadLetter{Subject: "orders.failed", Attempts: 3},
		Out:        []config.Output{{Subject: "orders.done"}},
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	if len(rendered.WorkflowTemplates) != 3 {
		t.Fatalf("WorkflowTemplates = %d, want 3", len(rendered.WorkflowTemplates))
	}
	if len(rendered.WorkConfigMaps) != 3 {
		t.Fatalf("Work ConfigMaps = %d, want 3", len(rendered.WorkConfigMaps))
	}
	if len(rendered.CronWorkflows) != 1 {
		t.Fatalf("CronWorkflows = %d, want 1", len(rendered.CronWorkflows))
	}

	template := findWorkflowTemplate(t, rendered, "weekday-report")
	if template.Namespace != "orders" {
		t.Errorf("schedule template namespace = %q, want orders", template.Namespace)
	}
	assertLabels(t, template.Labels)
	assertAnnotations(t, template.Annotations)
	assertOwnerReference(t, template.OwnerReferences, cfg)
	if got := parameterNames(template.Spec.Arguments.Parameters); !equalStrings(got, []string{"namespace", "name"}) {
		t.Errorf("schedule template arguments = %v, want [namespace name]", got)
	}
	if got := parameterNames(template.Spec.Templates[0].Inputs.Parameters); !equalStrings(got, []string{"namespace", "name"}) {
		t.Errorf("schedule template inputs = %v, want [namespace name]", got)
	}
	wantArgs := []string{
		"{{workflow.name}}",
		"{{inputs.parameters.namespace}}",
		"{{inputs.parameters.name}}",
		"{{retries}}",
	}
	if got := template.Spec.Templates[0].Container.Args; !equalStrings(got, wantArgs) {
		t.Errorf("schedule work args = %v, want %v", got, wantArgs)
	}

	work := findWorkConfigMap(t, rendered, "weekday-report-work")
	if work.Labels[apply.ComponentLabel] != apply.WorkComponent {
		t.Errorf("schedule work component = %q, want %q", work.Labels[apply.ComponentLabel], apply.WorkComponent)
	}
	assertOwnerReference(t, work.OwnerReferences, cfg)
	workConfig := readWorkConfig(t, work)
	if workConfig.Cron != "0 9 * * 1-5" {
		t.Errorf("schedule work cron = %q, want 0 9 * * 1-5", workConfig.Cron)
	}
	if !equalStrings(workConfig.Command, []string{"./report.sh"}) {
		t.Errorf("schedule work command = %v", workConfig.Command)
	}
	if !equalStrings(workConfig.Args, []string{"daily"}) {
		t.Errorf("schedule work args = %v", workConfig.Args)
	}
	if workConfig.Attempts != 3 {
		t.Errorf("schedule work attempts = %d, want 3", workConfig.Attempts)
	}
	if len(workConfig.Out) != 1 || workConfig.Out[0].Subject != "orders.done" {
		t.Errorf("schedule work outputs = %+v", workConfig.Out)
	}

	cronWorkflow := rendered.CronWorkflows[0]
	if cronWorkflow.Name != "weekday-report" || cronWorkflow.Namespace != "orders" {
		t.Errorf("CronWorkflow = %s/%s, want orders/weekday-report", cronWorkflow.Namespace, cronWorkflow.Name)
	}
	if cronWorkflow.Labels[apply.ComponentLabel] != apply.ScheduleComponent {
		t.Errorf("CronWorkflow component = %q, want %q", cronWorkflow.Labels[apply.ComponentLabel], apply.ScheduleComponent)
	}
	assertLabels(t, cronWorkflow.Labels)
	assertAnnotations(t, cronWorkflow.Annotations)
	assertOwnerReference(t, cronWorkflow.OwnerReferences, cfg)
	if !equalStrings(cronWorkflow.Spec.Schedules, []string{"0 9 * * 1-5"}) {
		t.Errorf("CronWorkflow schedules = %v", cronWorkflow.Spec.Schedules)
	}
	if cronWorkflow.Spec.Timezone != "UTC" {
		t.Errorf("CronWorkflow timezone = %q, want UTC", cronWorkflow.Spec.Timezone)
	}
	if cronWorkflow.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("CronWorkflow concurrencyPolicy = %q, want Forbid", cronWorkflow.Spec.ConcurrencyPolicy)
	}
	if cronWorkflow.Spec.WorkflowSpec.WorkflowTemplateRef == nil ||
		cronWorkflow.Spec.WorkflowSpec.WorkflowTemplateRef.Name != "weekday-report" {
		t.Errorf("CronWorkflow template ref = %+v", cronWorkflow.Spec.WorkflowSpec.WorkflowTemplateRef)
	}
	parameters := cronWorkflow.Spec.WorkflowSpec.Arguments.Parameters
	if len(parameters) != 2 {
		t.Fatalf("CronWorkflow arguments = %+v, want namespace and name", parameters)
	}
	if parameters[0].Name != "namespace" || parameters[0].Value != "orders" {
		t.Errorf("CronWorkflow namespace argument = %+v", parameters[0])
	}
	if parameters[1].Name != "name" || parameters[1].Value != "weekday-report" {
		t.Errorf("CronWorkflow name argument = %+v", parameters[1])
	}
}

func TestRenderResourcesUsesScheduleTimezone(t *testing.T) {
	tests := []struct {
		name     string
		cron     string
		schedule string
		timezone string
	}{
		{
			name:     "TZ prefix",
			cron:     "TZ=America/New_York 0 9 * * *",
			schedule: "0 9 * * *",
			timezone: "America/New_York",
		},
		{
			name:     "CRON_TZ prefix",
			cron:     "CRON_TZ=Asia/Tokyo 0 9 * * *",
			schedule: "0 9 * * *",
			timezone: "Asia/Tokyo",
		},
		{
			name:     "UTC default",
			cron:     "0 9 * * *",
			schedule: "0 9 * * *",
			timezone: "UTC",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Spec.Triggers = nil
			cfg.Spec.Schedule = []apply.OctobaWorkflow{{
				Name:    "weekday-report",
				Cron:    tt.cron,
				Command: []string{"run"},
			}}

			rendered, err := RenderResources(cfg, testCluster())
			if err != nil {
				t.Fatalf("RenderResources() error = %v", err)
			}
			cronWorkflow := rendered.CronWorkflows[0]
			if !equalStrings(cronWorkflow.Spec.Schedules, []string{tt.schedule}) {
				t.Errorf("CronWorkflow schedules = %v, want %v", cronWorkflow.Spec.Schedules, tt.schedule)
			}
			if cronWorkflow.Spec.Timezone != tt.timezone {
				t.Errorf("CronWorkflow timezone = %q, want %q", cronWorkflow.Spec.Timezone, tt.timezone)
			}
		})
	}
}

func TestRenderResourcesBuildsScheduleWithoutTriggers(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"run"},
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	if len(rendered.WorkflowTemplates) != 1 ||
		len(rendered.WorkConfigMaps) != 1 ||
		len(rendered.CronWorkflows) != 1 {
		t.Errorf(
			"resources = %d templates, %d ConfigMaps, %d CronWorkflows, want 1 each",
			len(rendered.WorkflowTemplates),
			len(rendered.WorkConfigMaps),
			len(rendered.CronWorkflows),
		)
	}
}

func TestRenderResourcesUsesRootDefaults(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = []apply.OctobaWorkflow{{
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
	cfg.Spec.Triggers[0].TTL = "not-a-duration"

	if _, err := RenderResources(cfg, testCluster()); err == nil {
		t.Fatal("RenderResources() error = nil, want invalid TTL")
	}
}

func TestRenderResourcesRejectsOutOfRangeTTL(t *testing.T) {
	tests := []struct {
		name  string
		setup func(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig)
	}{
		{
			name: "workflow TTL below one second",
			setup: func(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) {
				cfg.Spec.Triggers[0].TTL = "500ms"
			},
		},
		{
			name: "workflow TTL above int32 seconds",
			setup: func(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) {
				cfg.Spec.Triggers[0].TTL = "600000h"
			},
		},
		{
			name: "cluster TTL below one second",
			setup: func(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) {
				cluster.Limits.WorkflowTTL = "500ms"
			},
		},
		{
			name: "cluster TTL above int32 seconds",
			setup: func(cfg *apply.OctobaConfig, cluster *apply.ClusterConfig) {
				cluster.Limits.WorkflowTTL = "600000h"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cluster := testCluster()
			tt.setup(cfg, cluster)

			if _, err := RenderResources(cfg, cluster); err == nil {
				t.Fatal("RenderResources() error = nil, want out-of-range TTL")
			}
		})
	}
}

func TestRenderResourcesRequiresWorkflowName(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].Name = ""

	if _, err := RenderResources(cfg, testCluster()); err == nil {
		t.Fatal("RenderResources() error = nil, want missing name")
	}
}

func TestRenderResourcesIncludesOnlyReferencedSchemas(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string"},
			},
		},
		"invoice": {"type": "object"},
		"unused":  {"type": "object"},
	}
	cfg.Spec.Triggers[0].Input = &config.Input{Schema: "order"}
	cfg.Spec.Triggers[0].Out = []config.Output{{Subject: "orders.done", Schema: "invoice"}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	work := readWorkConfig(t, findWorkConfigMap(t, rendered, "orders-created-work"))
	if work.Input == nil || work.Input.Schema != "order" {
		t.Errorf("work input = %+v, want the order schema reference", work.Input)
	}
	if len(work.Out) != 1 || work.Out[0].Schema != "invoice" {
		t.Errorf("work outputs = %+v, want the invoice schema reference", work.Out)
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

	other := readWorkConfig(t, findWorkConfigMap(t, rendered, "orders-manual-work"))
	if len(other.Schemas) != 0 {
		t.Errorf("workflow without schemas has %d, want none", len(other.Schemas))
	}
}

func TestRenderResourcesIncludesScheduleOutputSchema(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"invoice": {"type": "object"},
		"unused":  {"type": "object"},
	}
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"run"},
		Out:     []config.Output{{Subject: "review.created", Schema: "invoice"}},
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	work := readWorkConfig(t, findWorkConfigMap(t, rendered, "weekday-report-work"))
	if len(work.Schemas) != 1 {
		t.Fatalf("work schemas = %d, want the invoice document", len(work.Schemas))
	}
	if _, ok := work.Schemas["invoice"]; !ok {
		t.Error("work schemas are missing the schedule output schema")
	}
	if _, ok := work.Schemas["unused"]; ok {
		t.Error("work schemas include an unused schema")
	}
}

func TestRenderResourcesReturnsWorkConfigMarshalError(t *testing.T) {
	tests := []struct {
		name      string
		configure func(*apply.OctobaConfig)
	}{
		{
			name: "trigger",
			configure: func(cfg *apply.OctobaConfig) {
				cfg.Spec.Triggers[0].Out = []config.Output{{Subject: "orders.done", Schema: "broken"}}
			},
		},
		{
			name: "schedule",
			configure: func(cfg *apply.OctobaConfig) {
				cfg.Spec.Triggers = nil
				cfg.Spec.Schedule = []apply.OctobaWorkflow{{
					Name:    "scheduled",
					Cron:    "0 9 * * *",
					Command: []string{"run"},
					Out:     []config.Output{{Subject: "orders.done", Schema: "broken"}},
				}}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			tt.configure(cfg)
			cfg.Spec.Schemas = map[string]map[string]any{
				"broken": {"value": func() {}},
			}

			_, err := RenderResources(cfg, testCluster())
			if err == nil {
				t.Fatal("RenderResources() error = nil, want marshal error")
			}
			if !strings.Contains(err.Error(), "marshal work config") {
				t.Errorf("RenderResources() error = %v, want marshal work config", err)
			}
		})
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
			Triggers: []apply.OctobaWorkflow{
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

func findWorkflowTemplate(t *testing.T, rendered *Resources, name string) *apply.WorkflowTemplate {
	t.Helper()
	for _, template := range rendered.WorkflowTemplates {
		if template.Name == name {
			return template
		}
	}
	t.Fatalf("WorkflowTemplate %q not found", name)
	return nil
}

func findWorkConfigMap(t *testing.T, rendered *Resources, name string) *corev1.ConfigMap {
	t.Helper()
	for _, configMap := range rendered.WorkConfigMaps {
		if configMap.Name == name {
			return configMap
		}
	}
	t.Fatalf("work ConfigMap %q not found", name)
	return nil
}

func parameterNames(parameters []apply.Parameter) []string {
	names := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		names = append(names, parameter.Name)
	}
	return names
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
