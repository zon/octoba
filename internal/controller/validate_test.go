package controller

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestReconcileReportsNamespaceNotAllowed(t *testing.T) {
	cfg := testConfig()
	cluster := testCluster()
	cluster.RepoNamespaces = []string{"other"}
	store := &memoryStore{}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Cluster = cluster

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a namespace problem")
	}
	assertReady(t, status.last, "False", ReasonNamespaceNotAllowed)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileReportsMissingSecrets(t *testing.T) {
	tests := []struct {
		name   string
		remove func(map[string]*corev1.Secret)
	}{
		{
			name: "NATS Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/"+apply.NATSSecretName)
			},
		},
		{
			name: "git key",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets["orders/"+apply.GitSecretName].Data, apply.GitPrivateKey)
			},
		},
		{
			name: "mounted Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/workflow-secret")
			},
		},
		{
			name: "mounted key",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets["orders/workflow-secret"].Data, "key")
			},
		},
		{
			name: "OpenCode Secret",
			remove: func(secrets map[string]*corev1.Secret) {
				delete(secrets, "orders/orders-opencode")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig()
			secrets := testSecrets(cfg)
			test.remove(secrets)
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, secrets, status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want a missing Secret")
			}
			assertReady(t, status.last, "False", ReasonMissingSecret)
			if len(store.creates) != 0 {
				t.Errorf("creates = %d, want 0", len(store.creates))
			}
		})
	}
}

func TestReconcileReportsNilSecretReader(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Secrets = nil

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a nil Secret reader error")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "Secret reader is nil")
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileReportsInvalidWorkflowNames(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[1].Name = cfg.Spec.Triggers[0].Name
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want duplicate workflow names")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestRecordWorkflowNameRejectsTrimmedDuplicate(t *testing.T) {
	names := map[string]string{}
	if err := recordWorkflowName(names, "spec.triggers[0]", "orders-created"); err != nil {
		t.Fatalf("recordWorkflowName() error = %v", err)
	}
	err := recordWorkflowName(names, "spec.schedule[0]", "orders-created ")
	if err == nil {
		t.Fatal("recordWorkflowName() error = nil, want a duplicate name")
	}
	if !strings.Contains(err.Error(), "already used by spec.triggers[0]") {
		t.Errorf("recordWorkflowName() error = %q, want the previous field", err)
	}
}

func TestReconcileRejectsInvalidWorkflowNames(t *testing.T) {
	tests := []struct {
		name     string
		config   func() *apply.OctobaConfig
		contains []string
	}{
		{
			name: "empty trigger name",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = ""
				return cfg
			},
			contains: []string{"spec.triggers[0].name", "required"},
		},
		{
			name: "long trigger name",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = strings.Repeat("a", config.MaxWorkflowNameLength+1)
				return cfg
			},
			contains: []string{"spec.triggers[0].name", "63"},
		},
		{
			name: "uppercase trigger name",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = "Orders-Created"
				return cfg
			},
			contains: []string{"spec.triggers[0].name", "not a valid workflow name"},
		},
		{
			name: "underscore trigger name",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = "orders_created"
				return cfg
			},
			contains: []string{"spec.triggers[0].name", "not a valid workflow name"},
		},
		{
			name: "trailing space trigger name",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = "orders-created "
				return cfg
			},
			contains: []string{"spec.triggers[0].name", "not a valid workflow name"},
		},
		{
			name: "empty schedule name",
			config: func() *apply.OctobaConfig {
				return testScheduleConfig("", "0 9 * * 1-5")
			},
			contains: []string{"spec.schedule[0].name", "required"},
		},
		{
			name: "long schedule name",
			config: func() *apply.OctobaConfig {
				return testScheduleConfig(strings.Repeat("a", config.MaxScheduleNameLength+1), "0 9 * * 1-5")
			},
			contains: []string{"spec.schedule[0].name", "52"},
		},
		{
			name: "invalid schedule name",
			config: func() *apply.OctobaConfig {
				return testScheduleConfig("Weekday Report", "0 9 * * 1-5")
			},
			contains: []string{"spec.schedule[0].name", "not a valid workflow name"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.config()
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want an invalid name")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.contains...)
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
			}
		})
	}
}

func TestReconcileReportsNameCollisionAcrossTriggersAndSchedules(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    cfg.Spec.Triggers[0].Name,
		Cron:    "@hourly",
		Command: []string{"run"},
	}}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a duplicate name")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "spec.schedule[0].name", "explicit name")
}

func TestReconcileRejectsInvalidSchedules(t *testing.T) {
	tests := []struct {
		name     string
		schedule apply.OctobaWorkflow
		contains []string
	}{
		{
			name:     "empty cron",
			schedule: apply.OctobaWorkflow{Name: "weekday-report", Command: []string{"run"}},
			contains: []string{"cron", "required"},
		},
		{
			name:     "invalid cron",
			schedule: apply.OctobaWorkflow{Name: "weekday-report", Cron: "not a cron", Command: []string{"run"}},
			contains: []string{"cron", "invalid cron expression"},
		},
		{
			name: "subjects",
			schedule: apply.OctobaWorkflow{
				Name:     "weekday-report",
				Cron:     "@hourly",
				Subjects: []string{"orders.created"},
				Command:  []string{"run"},
			},
			contains: []string{"subjects", "must not be set"},
		},
		{
			name: "input",
			schedule: apply.OctobaWorkflow{
				Name:    "weekday-report",
				Cron:    "@hourly",
				Input:   &config.Input{Schema: "order"},
				Command: []string{"run"},
			},
			contains: []string{"input", "must not be set"},
		},
		{
			name: "prompt mapping",
			schedule: apply.OctobaWorkflow{
				Name:   "weekday-report",
				Cron:   "@hourly",
				Prompt: "Review {{body.order.id}}",
			},
			contains: []string{"prompt", "mapping"},
		},
		{
			name: "command mapping",
			schedule: apply.OctobaWorkflow{
				Name:    "weekday-report",
				Cron:    "@hourly",
				Command: []string{"run", "{{subject}}"},
			},
			contains: []string{"command[1]", "mapping"},
		},
		{
			name: "args mapping",
			schedule: apply.OctobaWorkflow{
				Name:    "weekday-report",
				Cron:    "@hourly",
				Command: []string{"run"},
				Args:    []string{"{{header.tenant}}"},
			},
			contains: []string{"args[0]", "mapping"},
		},
		{
			name: "output default mapping",
			schedule: apply.OctobaWorkflow{
				Name:    "weekday-report",
				Cron:    "@hourly",
				Command: []string{"run"},
				Out: []config.Output{{
					Subject: "review.created",
					Default: "{{body.order.total}}",
				}},
			},
			contains: []string{"out[0].default", "mapping"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Spec.Triggers = nil
			cfg.Spec.Schedule = []apply.OctobaWorkflow{tt.schedule}
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want an invalid schedule")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.contains...)
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
			}
		})
	}
}

func TestReconcileAcceptsWorkflowNamesAtTheLimit(t *testing.T) {
	tests := []struct {
		name string
		cfg  *apply.OctobaConfig
	}{
		{
			name: "trigger name",
			cfg: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].Name = strings.Repeat("a", config.MaxWorkflowNameLength)
				return cfg
			}(),
		},
		{
			name: "schedule name",
			cfg: testScheduleConfig(
				strings.Repeat("a", config.MaxScheduleNameLength),
				"0 9 * * 1-5",
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &memoryStore{}
			status := &memoryStatus{}

			if err := testReconciler(store, testSecrets(tt.cfg), status).Reconcile(context.Background(), tt.cfg); err != nil {
				t.Fatalf("Reconcile() error = %v", err)
			}
			assertReady(t, status.last, "True", ReasonReconciled)
		})
	}
}

func TestReconcileReportsErrorForTransientFailure(t *testing.T) {
	apiErr := errors.New("api timeout")
	tests := []struct {
		name     string
		config   func() *apply.OctobaConfig
		prepare  func(*Reconciler)
		contains string
	}{
		{
			name:   "Secret read failure",
			config: testConfig,
			prepare: func(reconciler *Reconciler) {
				reconciler.Secrets = &memorySecretReader{err: apiErr}
			},
			contains: apiErr.Error(),
		},
		{
			name:   "CRD check failure",
			config: func() *apply.OctobaConfig { return testScheduleConfig("weekday-report", "0 9 * * 1-5") },
			prepare: func(reconciler *Reconciler) {
				reconciler.CRDs = &errorCRDChecker{err: apiErr}
			},
			contains: apiErr.Error(),
		},
		{
			name:   "nil CRD checker",
			config: func() *apply.OctobaConfig { return testScheduleConfig("weekday-report", "0 9 * * 1-5") },
			prepare: func(reconciler *Reconciler) {
				reconciler.CRDs = nil
			},
			contains: "CRD checker is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.config()
			status := &memoryStatus{}
			reconciler := testReconciler(&memoryStore{}, testSecrets(cfg), status)
			tt.prepare(reconciler)

			err := reconciler.Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want a transient failure")
			}
			assertReady(t, status.last, "False", ReasonError)
			assertMessage(t, status.last, tt.contains)
		})
	}
}

func TestReconcileRejectsMissingCronWorkflowCRD(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	existing := testOwnedTemplate(cfg, "orders-created", "old-image")
	store := &memoryStore{existing: apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{existing},
	}}
	status := &memoryStatus{}
	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.CRDs = &KubernetesCRDChecker{Dynamic: testDynamicClient(false)}

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a missing CronWorkflow CRD")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "CronWorkflow", "CRD", cronWorkflowCRDName)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
	if existing.Spec.Templates[0].Container.Image != "old-image" {
		t.Error("existing WorkflowTemplate was changed")
	}
}

func TestReconcileLeavesResourcesOnInvalidSchedule(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "not a cron")
	existing := testOwnedTemplate(cfg, "orders-created", "old-image")
	store := &memoryStore{existing: apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{existing},
	}}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want an invalid schedule")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
	if existing.Spec.Templates[0].Container.Image != "old-image" {
		t.Error("existing WorkflowTemplate was changed")
	}
}

func TestReconcileRejectsEmptyWorkflowLists(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Webhooks = nil
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = nil
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want empty workflow lists")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "webhook", "trigger", "schedule")
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileAcceptsWebhookOnlyConfig(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = nil
	cfg.Spec.Webhooks = []apply.OctobaWebhook{{
		Subject: "github.zon/orders.pr-comment",
		Events:  []string{"Issue_Comment", "issue_comment"},
		Filters: config.Filters{
			Require: []config.Filter{{Path: "sender.login", Values: []string{"zon"}}},
		},
	}}
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
	if want := []string{"issue_comment"}; !reflect.DeepEqual(cfg.Spec.Webhooks[0].Events, want) {
		t.Errorf("events = %v, want %v", cfg.Spec.Webhooks[0].Events, want)
	}
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf(
			"operations = %d, want none",
			len(store.creates)+len(store.updates)+len(store.deletes),
		)
	}
}

func TestReconcileRejectsInvalidWebhooks(t *testing.T) {
	tests := []struct {
		name     string
		webhook  apply.OctobaWebhook
		contains []string
	}{
		{
			name:     "missing subject",
			webhook:  apply.OctobaWebhook{},
			contains: []string{"spec.webhooks[0].subject", "required"},
		},
		{
			name:     "wildcard subject star",
			webhook:  apply.OctobaWebhook{Subject: "github.zon/orders.*"},
			contains: []string{"spec.webhooks[0].subject", "wildcard"},
		},
		{
			name:     "wildcard subject greater-than",
			webhook:  apply.OctobaWebhook{Subject: "github.zon/orders.>"},
			contains: []string{"spec.webhooks[0].subject", "wildcard"},
		},
		{
			name: "event with dot",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Events:  []string{"pull_request.opened"},
			},
			contains: []string{"spec.webhooks[0].events[0]", "pull_request.opened"},
		},
		{
			name: "event with wildcard",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Events:  []string{"*"},
			},
			contains: []string{"spec.webhooks[0].events[0]", "wildcard"},
		},
		{
			name: "event with whitespace",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Events:  []string{"pull request"},
			},
			contains: []string{"spec.webhooks[0].events[0]", "whitespace"},
		},
		{
			name: "empty event",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Events:  []string{""},
			},
			contains: []string{"spec.webhooks[0].events[0]", "empty"},
		},
		{
			name: "missing filter path",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Filters: config.Filters{
					Require: []config.Filter{{Values: []string{"refs/heads/main"}}},
				},
			},
			contains: []string{"spec.webhooks[0].filters.require[0].path", "required"},
		},
		{
			name: "empty filter path segment",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Filters: config.Filters{
					Require: []config.Filter{{Path: "sender..login", Values: []string{"zon"}}},
				},
			},
			contains: []string{"spec.webhooks[0].filters.require[0].path", "empty segment"},
		},
		{
			name: "missing filter values",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Filters: config.Filters{
					Reject: []config.Filter{{Path: "sender.login"}},
				},
			},
			contains: []string{"spec.webhooks[0].filters.reject[0].values", "required"},
		},
		{
			name: "empty filter value",
			webhook: apply.OctobaWebhook{
				Subject: "github.zon/orders.push",
				Filters: config.Filters{
					Reject: []config.Filter{{Path: "sender.login", Values: []string{"bot", ""}}},
				},
			},
			contains: []string{"spec.webhooks[0].filters.reject[0].values[1]", "empty"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Spec.Triggers = nil
			cfg.Spec.Schedule = nil
			cfg.Spec.Webhooks = []apply.OctobaWebhook{tt.webhook}
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want an invalid webhook")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.contains...)
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf(
					"operations = %d, want none",
					len(store.creates)+len(store.updates)+len(store.deletes),
				)
			}
		})
	}
}

func TestReconcileCompilesSchemaDocuments(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {
			"type":     "object",
			"required": []any{"id"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"},
			},
		},
	}
	cfg.Spec.Triggers[0].Input = &config.Input{Schema: "order"}
	cfg.Spec.Triggers[0].Out[0].Schema = "order"
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
	if len(store.creates) == 0 {
		t.Error("Reconcile() created no generated resources, want the workflow resources")
	}
}

func TestReconcileRecompilesStoredSchemas(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {"type": "object"},
	}
	cfg.Spec.Triggers[0].Input = &config.Input{Schema: "order"}

	if err := testReconciler(&memoryStore{}, testSecrets(cfg), &memoryStatus{}).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("first Reconcile() error = %v", err)
	}

	cfg.Spec.Schemas["order"]["type"] = "banana"
	store := &memoryStore{}
	status := &memoryStatus{}
	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("second Reconcile() error = nil, want the changed document to fail")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "order", "/type")
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileRejectsInvalidSchemaDocuments(t *testing.T) {
	tests := []struct {
		name     string
		schemas  map[string]map[string]any
		contains []string
	}{
		{
			name:     "does not compile",
			schemas:  map[string]map[string]any{"order": {"type": "banana"}},
			contains: []string{"order", "/type"},
		},
		{
			name:     "not an object",
			schemas:  map[string]map[string]any{"order": nil},
			contains: []string{"order", "object"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Spec.Schemas = tt.schemas
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want an invalid schema document")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.contains...)
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
			}
		})
	}
}

func TestReconcileRejectsMissingSchemaReferences(t *testing.T) {
	tests := []struct {
		name     string
		config   func() *apply.OctobaConfig
		contains []string
	}{
		{
			name: "trigger input",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Schemas = map[string]map[string]any{"order": {"type": "object"}}
				cfg.Spec.Triggers[0].Input = &config.Input{Schema: "absent"}
				return cfg
			},
			contains: []string{"spec.triggers[0].input.schema", "absent", "schema"},
		},
		{
			name: "trigger output",
			config: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Schemas = map[string]map[string]any{"order": {"type": "object"}}
				cfg.Spec.Triggers[0].Out = []config.Output{{Subject: "orders.done", Schema: "absent"}}
				return cfg
			},
			contains: []string{"spec.triggers[0].out[0].schema", "absent", "schema"},
		},
		{
			name: "schedule output",
			config: func() *apply.OctobaConfig {
				cfg := testScheduleConfig("weekday-report", "@hourly")
				cfg.Spec.Schemas = map[string]map[string]any{"order": {"type": "object"}}
				cfg.Spec.Schedule[0].Out = []config.Output{{Subject: "review.created", Schema: "absent"}}
				return cfg
			},
			contains: []string{"spec.schedule[0].out[0].schema", "absent", "schema"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.config()
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want a missing schema reference")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.contains...)
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
			}
		})
	}
}

func TestReconcileRejectsFanoutOutputWithConflictingSchema(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {"type": "object"},
	}
	cfg.Spec.Triggers[0].Out = []config.Output{{
		Subject: "orders.item",
		Schema:  "order",
		Fanout:  true,
	}}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a fanout schema conflict")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "spec.triggers[0].out[0].schema", "order", "fanout")
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileAcceptsFanoutOutputWithArraySchema(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {"type": "array"},
	}
	cfg.Spec.Triggers[0].Out = []config.Output{{
		Subject: "orders.item",
		Schema:  "order",
		Fanout:  true,
	}}
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
}

func TestReconcileAcceptsScheduleWithoutTriggers(t *testing.T) {
	cfg := testConfig()
	schedule := cfg.Spec.Triggers[0]
	schedule.Name = "weekday-report"
	schedule.Subjects = nil
	schedule.Cron = "0 9 * * 1-5"
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = []apply.OctobaWorkflow{schedule}
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
}

func TestReconcileReportsInvalidRenderedResourceSize(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[1].Args = []string{string(make([]byte, maxResourceBytes))}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want an oversized resource")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	if len(store.creates) != 0 {
		t.Errorf("creates = %d, want 0", len(store.creates))
	}
}

func TestReconcileReportsOversizedSchemas(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schemas = map[string]map[string]any{
		"unused": {"type": "object", "description": strings.Repeat("a", maxResourceBytes)},
	}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want an oversized schema map")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "spec.schemas")
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileReportsOversizedWorkConfigMapFromSchema(t *testing.T) {
	cfg := testConfig()
	size := maxResourceBytes * 3 / 5
	cfg.Spec.Schemas = map[string]map[string]any{
		"order": {"type": "object", "description": strings.Repeat("a", size)},
	}
	cfg.Spec.Triggers[1].Input = &config.Input{Schema: "order"}
	cfg.Spec.Triggers[1].Args = []string{strings.Repeat("b", size)}
	store := &memoryStore{}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want an oversized work ConfigMap")
	}
	assertReady(t, status.last, "False", ReasonInvalid)
	assertMessage(t, status.last, "orders-manual-work", "ConfigMap")
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
}

func TestReconcileReportsNameConflictBeforeChanges(t *testing.T) {
	cfg := testConfig()
	existing := &apply.WorkflowTemplate{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "orders-created",
			Namespace: "orders",
			Labels: map[string]string{
				apply.ManagedByLabel: ManagedByValue,
				apply.PartOfLabel:    "github.com/zon/other",
				apply.InstanceLabel:  "config",
			},
			Annotations: map[string]string{
				apply.RepositoryAnnotation: "github.com/zon/other",
			},
		},
	}
	store := &memoryStore{existing: apply.ExistingResources{
		WorkflowTemplates: []*apply.WorkflowTemplate{existing},
	}}
	status := &memoryStatus{}

	err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a name conflict")
	}
	var conflict *NameConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("Reconcile() error = %T %v, want NameConflictError", err, err)
	}
	assertReady(t, status.last, "False", ReasonNameConflict)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
	if len(existing.Spec.Templates) != 0 {
		t.Error("conflicting WorkflowTemplate was changed")
	}
}

func TestReconcileWritesReadyStatus(t *testing.T) {
	cfg := testConfig()
	cfg.Generation = 7
	store := &memoryStore{}
	status := &memoryStatus{}

	if err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	assertReady(t, status.last, "True", ReasonReconciled)
	if status.last.Status.ObservedGeneration != 7 {
		t.Errorf("observedGeneration = %d, want 7", status.last.Status.ObservedGeneration)
	}
	condition, ok := ReadyCondition(status.last)
	if !ok {
		t.Fatal("status has no Ready condition")
	}
	if condition.ObservedGeneration != 7 {
		t.Errorf("condition observedGeneration = %d, want 7", condition.ObservedGeneration)
	}
	if condition.Message != "Applied 2 workflows" {
		t.Errorf("condition message = %q, want the applied workflow count", condition.Message)
	}
	if status.writes != 1 {
		t.Errorf("status writes = %d, want 1", status.writes)
	}
}

func TestKubernetesSecretReaderRejectsNilClient(t *testing.T) {
	tests := []struct {
		name   string
		reader SecretReader
	}{
		{name: "nil reader", reader: (*KubernetesSecretReader)(nil)},
		{name: "nil client", reader: &KubernetesSecretReader{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.reader.GetSecret(context.Background(), "orders", "nats")
			if err == nil {
				t.Fatal("GetSecret() error = nil, want a nil client error")
			}
			if !strings.Contains(err.Error(), "client is nil") {
				t.Errorf("GetSecret() error = %q, want a nil client error", err)
			}
		})
	}
}

func testReconciler(store apply.ResourceStore, secrets map[string]*corev1.Secret, status *memoryStatus) *Reconciler {
	return &Reconciler{
		Resources: store,
		Cluster:   testCluster(),
		Secrets:   &memorySecretReader{secrets: secrets},
		CRDs:      &KubernetesCRDChecker{Dynamic: testDynamicClient(true)},
		Status:    status,
	}
}

func testScheduleConfig(name, cron string) *apply.OctobaConfig {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    name,
		Cron:    cron,
		Command: []string{"run"},
	}}
	return cfg
}

func testDynamicClient(cronWorkflowCRD bool) dynamic.Interface {
	var objects []runtime.Object
	if cronWorkflowCRD {
		objects = append(objects, &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "apiextensions.k8s.io/v1",
			"kind":       "CustomResourceDefinition",
			"metadata":   map[string]interface{}{"name": cronWorkflowCRDName},
		}})
	}
	return dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)
}

func assertMessage(t *testing.T, cfg *apply.OctobaConfig, contains ...string) {
	t.Helper()
	if cfg == nil {
		t.Fatal("controller wrote no status")
	}
	condition, ok := ReadyCondition(cfg)
	if !ok {
		t.Fatal("status has no Ready condition")
	}
	for _, part := range contains {
		if !strings.Contains(condition.Message, part) {
			t.Errorf("Ready message = %q, want it to contain %q", condition.Message, part)
		}
	}
}

func testSecrets(cfg *apply.OctobaConfig) map[string]*corev1.Secret {
	return map[string]*corev1.Secret{
		"orders/" + apply.NATSSecretName: {
			ObjectMeta: metav1.ObjectMeta{Name: apply.NATSSecretName, Namespace: cfg.Namespace},
		},
		"orders/" + apply.GitSecretName: {
			ObjectMeta: metav1.ObjectMeta{Name: apply.GitSecretName, Namespace: cfg.Namespace},
			Data:       map[string][]byte{apply.GitPrivateKey: []byte("key")},
		},
		"orders/shared": {
			ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: cfg.Namespace},
		},
		"orders/workflow-secret": {
			ObjectMeta: metav1.ObjectMeta{Name: "workflow-secret", Namespace: cfg.Namespace},
			Data:       map[string][]byte{"key": []byte("value")},
		},
		"orders/" + cfg.Spec.OpenCodeSecret: {
			ObjectMeta: metav1.ObjectMeta{Name: cfg.Spec.OpenCodeSecret, Namespace: cfg.Namespace},
			Data:       map[string][]byte{apply.OpenCodeConfigKey: []byte("{}")},
		},
	}
}

type memorySecretReader struct {
	secrets map[string]*corev1.Secret
	err     error
}

func (r *memorySecretReader) GetSecret(
	_ context.Context,
	namespace string,
	name string,
) (*corev1.Secret, error) {
	if r.err != nil {
		return nil, r.err
	}
	secret, ok := r.secrets[namespace+"/"+name]
	if !ok {
		return nil, apierrors.NewNotFound(corev1.Resource("secrets"), name)
	}
	return secret.DeepCopy(), nil
}

type errorCRDChecker struct {
	err error
}

func (c *errorCRDChecker) CheckCRD(context.Context, string) error {
	return c.err
}

type memoryStatus struct {
	last   *apply.OctobaConfig
	writes int
}

func (s *memoryStatus) UpdateStatus(_ context.Context, cfg *apply.OctobaConfig) error {
	copied := *cfg
	copied.Status.Conditions = append([]apply.OctobaCondition(nil), cfg.Status.Conditions...)
	s.last = &copied
	s.writes++
	return nil
}

func assertReady(t *testing.T, cfg *apply.OctobaConfig, status, reason string) {
	t.Helper()
	if cfg == nil {
		t.Fatal("controller wrote no status")
	}
	condition, ok := ReadyCondition(cfg)
	if !ok {
		t.Fatal("status has no Ready condition")
	}
	if condition.Status != status || condition.Reason != reason {
		t.Errorf(
			"Ready = %s reason %q, want %s reason %q: %s",
			condition.Status,
			condition.Reason,
			status,
			reason,
			condition.Message,
		)
	}
}
