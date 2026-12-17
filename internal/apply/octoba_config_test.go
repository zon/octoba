package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestConvertConfigExpandsAuthoringValues(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
octobaNamespace: system
image: ghcr.io/zon/octoba:1.2.3
publishImage: ghcr.io/zon/octoba:9.9.9
model: anthropic/claude-sonnet-5-5
deadLetter: orders.failed
secrets:
  - shared
repos:
  - github.com/zon/octoba
  - uri: https://github.com/zon/other
    dir: other
    branch: dev
    workingDir: true
    githubInstallationId: "42"
triggers:
  orders.created:
    name: Orders Created
    command: [./run.sh]
    args: [--fast]
    image: registry.example.com/zon/review:v2
    deadLetter:
      subject: orders.dead
      attempts: 3
    ttl: 24h
    mutex: orders-lock
    subjects: [orders.shipped, orders.created]
    secrets:
      - orders-token
    out:
      - review.created
      - subject: audit.created
        env: AUDIT_PATH
        file: /outputs/audit.json
        default: '{"ok":true}'
  billing.paid:
    prompt: summarize {{body.total}}
    model: openai/gpt-5
`)

	identity := renderTestIdentity()
	got, err := ConvertConfig(cfg, identity)
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}

	if got.APIVersion != OctobaConfigAPIVersion || got.Kind != OctobaConfigKind {
		t.Errorf("type = %s %s, want %s %s", got.APIVersion, got.Kind, OctobaConfigAPIVersion, OctobaConfigKind)
	}
	if got.Name != identity.Identifier {
		t.Errorf("name = %q, want %q", got.Name, identity.Identifier)
	}
	if got.Namespace != cfg.Namespace {
		t.Errorf("namespace = %q, want %q", got.Namespace, cfg.Namespace)
	}
	if got.Labels[ManagedByLabel] != managedByValue || got.Labels[PartOfLabel] != identity.Identifier {
		t.Errorf("labels = %v, want the managed-by and part-of labels", got.Labels)
	}
	if got.Annotations[RepositoryAnnotation] != identity.Annotation {
		t.Errorf("annotations = %v, want the repository annotation", got.Annotations)
	}

	spec := got.Spec
	if spec.OctobaNamespace != "system" {
		t.Errorf("octobaNamespace = %q, want system", spec.OctobaNamespace)
	}
	if spec.Image == nil || spec.Image.Repository != "ghcr.io/zon/octoba" || spec.Image.Tag != "1.2.3" {
		t.Errorf("image = %#v, want the expanded top-level image", spec.Image)
	}
	if spec.PublishImage == nil || spec.PublishImage.Repository != "ghcr.io/zon/octoba" || spec.PublishImage.Tag != "9.9.9" {
		t.Errorf("publishImage = %#v, want the expanded publish image", spec.PublishImage)
	}
	if spec.Model != "anthropic/claude-sonnet-5-5" {
		t.Errorf("model = %q, want the top-level model", spec.Model)
	}
	if spec.DeadLetter == nil || spec.DeadLetter.Subject != "orders.failed" || spec.DeadLetter.Attempts != 1 {
		t.Errorf("deadLetter = %#v, want the expanded top-level dead letter", spec.DeadLetter)
	}
	if len(spec.Secrets) != 1 || spec.Secrets[0].Name != "shared" || spec.Secrets[0].DestDir != "/etc/octoba/secrets/shared" {
		t.Errorf("secrets = %#v, want the expanded shared Secret", spec.Secrets)
	}
	if len(spec.Repos) != 2 {
		t.Fatalf("repos = %#v, want two repositories", spec.Repos)
	}
	if spec.Repos[0].URI != "github.com/zon/octoba" || spec.Repos[0].Dir != "octoba" {
		t.Errorf("first repo = %#v, want the expanded URI shorthand", spec.Repos[0])
	}
	if spec.Repos[1].URI != "https://github.com/zon/other" ||
		spec.Repos[1].Dir != "other" ||
		spec.Repos[1].Branch != "dev" ||
		!spec.Repos[1].WorkingDir ||
		spec.Repos[1].GitHubInstallationID != "42" {
		t.Errorf("second repo = %#v, want the expanded repository object", spec.Repos[1])
	}

	orders := octobaConfigWorkflow(t, got, "orders-created")
	if orders.Name != "orders-created" {
		t.Errorf("workflow name = %q, want the normalized explicit name", orders.Name)
	}
	wantSubjects := []string{"orders.created", "orders.shipped"}
	if len(orders.Subjects) != len(wantSubjects) {
		t.Fatalf("workflow subjects = %v, want %v", orders.Subjects, wantSubjects)
	}
	for index, subject := range wantSubjects {
		if orders.Subjects[index] != subject {
			t.Errorf("workflow subjects = %v, want %v", orders.Subjects, wantSubjects)
			break
		}
	}
	if orders.Image == nil || orders.Image.Repository != "registry.example.com/zon/review" || orders.Image.Tag != "v2" {
		t.Errorf("workflow image = %#v, want the expanded workflow image", orders.Image)
	}
	if len(orders.Command) != 1 || orders.Command[0] != "./run.sh" {
		t.Errorf("workflow command = %v, want ./run.sh", orders.Command)
	}
	if len(orders.Args) != 1 || orders.Args[0] != "--fast" {
		t.Errorf("workflow args = %v, want --fast", orders.Args)
	}
	if orders.DeadLetter == nil || orders.DeadLetter.Subject != "orders.dead" || orders.DeadLetter.Attempts != 3 {
		t.Errorf("workflow deadLetter = %#v, want the workflow override", orders.DeadLetter)
	}
	if orders.TTL != "24h" {
		t.Errorf("workflow ttl = %q, want 24h", orders.TTL)
	}
	if orders.Mutex != "orders-lock" {
		t.Errorf("workflow mutex = %q, want orders-lock", orders.Mutex)
	}
	if len(orders.Secrets) != 2 || orders.Secrets[0].Name != "shared" || orders.Secrets[1].Name != "orders-token" {
		t.Errorf("workflow secrets = %#v, want the effective Secret mounts", orders.Secrets)
	}
	if len(orders.Out) != 2 {
		t.Fatalf("workflow outputs = %#v, want two outputs", orders.Out)
	}
	if orders.Out[0].Subject != "review.created" ||
		orders.Out[0].Env != "OUTPUT_REVIEW_CREATED" ||
		orders.Out[0].File != "/outputs/review-created.json" {
		t.Errorf("first output = %#v, want the expanded output object", orders.Out[0])
	}
	if orders.Out[1].Subject != "audit.created" ||
		orders.Out[1].Env != "AUDIT_PATH" ||
		orders.Out[1].File != "/outputs/audit.json" ||
		orders.Out[1].Default != `{"ok":true}` {
		t.Errorf("second output = %#v, want the output object", orders.Out[1])
	}

	billing := octobaConfigWorkflow(t, got, "zon-orders-1a2b3c4d-billing-paid")
	if billing.Prompt != "summarize {{body.total}}" {
		t.Errorf("prompt = %q, want the workflow prompt", billing.Prompt)
	}
	if len(billing.Command) != 0 {
		t.Errorf("command = %v, want none for a prompt workflow", billing.Command)
	}
	if billing.Model != "openai/gpt-5" {
		t.Errorf("workflow model = %q, want the workflow override", billing.Model)
	}
	if billing.Image == nil || billing.Image.Repository != "ghcr.io/zon/octoba" || billing.Image.Tag != "1.2.3" {
		t.Errorf("workflow image = %#v, want the top-level default", billing.Image)
	}
	if billing.DeadLetter == nil || billing.DeadLetter.Subject != "orders.failed" {
		t.Errorf("workflow deadLetter = %#v, want the top-level default", billing.DeadLetter)
	}

	wantOpenCodeSecret := RenderOpenCodeSecretName(identity.Identifier, "config")
	if spec.OpenCodeSecret != wantOpenCodeSecret {
		t.Errorf("openCodeSecret = %q, want %q", spec.OpenCodeSecret, wantOpenCodeSecret)
	}
}

func TestConvertConfigResolvesBooleanMutexToWorkflowConfigName(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
triggers:
  orders.created:
    command: [run]
    mutex: true
  dependencies.update:
    name: find-outdated-dependencies
    command: [run]
    mutex: true
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}

	orders := octobaConfigWorkflow(t, got, "zon-orders-1a2b3c4d-orders-created")
	if orders.Mutex != "orders-created" {
		t.Errorf("mutex = %q, want orders-created", orders.Mutex)
	}
	named := octobaConfigWorkflow(t, got, "find-outdated-dependencies")
	if named.Mutex != "find-outdated-dependencies" {
		t.Errorf("named mutex = %q, want find-outdated-dependencies", named.Mutex)
	}
}

func TestConvertConfigMarshalsObjectValues(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
image: ghcr.io/zon/octoba:1.2.3
deadLetter: orders.failed
secrets: [shared]
repos: [github.com/zon/octoba]
triggers:
  orders.created:
    command: [run]
    out: [review.created]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	spec, ok := raw["spec"].(map[string]any)
	if !ok {
		t.Fatalf("spec = %#v, want an object", raw["spec"])
	}
	for field, want := range map[string]string{"image": "repository", "publishImage": "repository", "deadLetter": "subject"} {
		object, ok := spec[field].(map[string]any)
		if !ok {
			t.Fatalf("spec.%s = %#v, want an object", field, spec[field])
		}
		if object[want] == nil {
			t.Errorf("spec.%s = %#v, want the expanded %s value", field, object, want)
		}
	}
	triggers, ok := spec["triggers"].([]any)
	if !ok || len(triggers) != 1 {
		t.Fatalf("spec.triggers = %#v, want one trigger", spec["triggers"])
	}
	trigger, ok := triggers[0].(map[string]any)
	if !ok {
		t.Fatalf("trigger = %#v, want an object", triggers[0])
	}
	if _, ok := trigger["image"].(map[string]any); !ok {
		t.Errorf("trigger image = %#v, want an object", trigger["image"])
	}
	outputs, ok := trigger["out"].([]any)
	if !ok || len(outputs) != 1 {
		t.Fatalf("trigger out = %#v, want one output", trigger["out"])
	}
	if _, ok := outputs[0].(map[string]any); !ok {
		t.Errorf("output = %#v, want an object", outputs[0])
	}
}

func TestConvertConfigConvertsSchedules(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
octobaNamespace: system
image: ghcr.io/zon/octoba:1.2.3
deadLetter: orders.failed
secrets: [shared]
repos: [github.com/zon/octoba]
schedule:
  "0 9 * * 1-5":
    name: weekday-report
    prompt: summarize orders
    model: openai/gpt-5
    image: registry.example.com/zon/report:v2
    deadLetter:
      subject: schedule.dead
      attempts: 2
    ttl: 12h
    mutex: report-lock
    secrets: [report-token]
    out:
      - report.created
      - subject: audit.created
        default: '{"ok":true}'
  "@hourly":
    command: [./sync.sh]
    args: [--fast]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	if len(got.Spec.Schedule) != 2 {
		t.Fatalf("schedule = %#v, want two schedules", got.Spec.Schedule)
	}

	report := octobaConfigSchedule(t, got, "weekday-report")
	if report.Cron != "0 9 * * 1-5" {
		t.Errorf("cron = %q, want the mapped cron expression", report.Cron)
	}
	if len(report.Subjects) != 0 {
		t.Errorf("subjects = %v, want none on a schedule", report.Subjects)
	}
	if report.Prompt != "summarize orders" {
		t.Errorf("prompt = %q, want the schedule prompt", report.Prompt)
	}
	if report.Model != "openai/gpt-5" {
		t.Errorf("model = %q, want the schedule override", report.Model)
	}
	if report.Image == nil || report.Image.Repository != "registry.example.com/zon/report" || report.Image.Tag != "v2" {
		t.Errorf("image = %#v, want the expanded schedule image", report.Image)
	}
	if report.DeadLetter == nil || report.DeadLetter.Subject != "schedule.dead" || report.DeadLetter.Attempts != 2 {
		t.Errorf("deadLetter = %#v, want the schedule override", report.DeadLetter)
	}
	if report.TTL != "12h" {
		t.Errorf("ttl = %q, want 12h", report.TTL)
	}
	if report.Mutex != "report-lock" {
		t.Errorf("mutex = %q, want report-lock", report.Mutex)
	}
	if len(report.Secrets) != 2 || report.Secrets[0].Name != "shared" || report.Secrets[1].Name != "report-token" {
		t.Errorf("secrets = %#v, want the effective Secret mounts", report.Secrets)
	}
	if len(report.Out) != 2 {
		t.Fatalf("out = %#v, want two outputs", report.Out)
	}
	if report.Out[0].Subject != "report.created" || report.Out[0].Env != "OUTPUT_REPORT_CREATED" {
		t.Errorf("first output = %#v, want the expanded output object", report.Out[0])
	}
	if report.Out[1].Subject != "audit.created" || report.Out[1].Default != `{"ok":true}` {
		t.Errorf("second output = %#v, want the output object", report.Out[1])
	}

	hourly := octobaConfigSchedule(t, got, "zon-orders-1a2b3c4d-schedule-hourly")
	if hourly.Cron != "@hourly" {
		t.Errorf("cron = %q, want @hourly", hourly.Cron)
	}
	if len(hourly.Command) != 1 || hourly.Command[0] != "./sync.sh" {
		t.Errorf("command = %v, want ./sync.sh", hourly.Command)
	}
	if len(hourly.Args) != 1 || hourly.Args[0] != "--fast" {
		t.Errorf("args = %v, want --fast", hourly.Args)
	}
	if hourly.Image == nil || hourly.Image.Repository != "ghcr.io/zon/octoba" || hourly.Image.Tag != "1.2.3" {
		t.Errorf("image = %#v, want the top-level default", hourly.Image)
	}
	if hourly.DeadLetter == nil || hourly.DeadLetter.Subject != "orders.failed" {
		t.Errorf("deadLetter = %#v, want the top-level default", hourly.DeadLetter)
	}
	if len(hourly.Secrets) != 1 || hourly.Secrets[0].Name != "shared" {
		t.Errorf("secrets = %#v, want the top-level default", hourly.Secrets)
	}
}

func TestConvertConfigMarshalsScheduleWithoutSubjects(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
schedule:
  "@hourly":
    command: [run]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	spec := raw["spec"].(map[string]any)
	schedules, ok := spec["schedule"].([]any)
	if !ok || len(schedules) != 1 {
		t.Fatalf("spec.schedule = %#v, want one schedule", spec["schedule"])
	}
	schedule := schedules[0].(map[string]any)
	if schedule["cron"] != "@hourly" {
		t.Errorf("cron = %#v, want @hourly", schedule["cron"])
	}
	if _, ok := schedule["subjects"]; ok {
		t.Errorf("schedule = %#v, want no subjects", schedule)
	}
	if _, ok := spec["triggers"]; ok {
		t.Errorf("spec = %#v, want no triggers", spec)
	}
}

func TestConvertConfigScheduleModelSetsOpenCodeSecret(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
schedule:
  "@hourly":
    prompt: summarize orders
    model: openai/gpt-5
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	want := RenderOpenCodeSecretName(renderTestIdentity().Identifier, "config")
	if got.Spec.OpenCodeSecret != want {
		t.Errorf("openCodeSecret = %q, want %q", got.Spec.OpenCodeSecret, want)
	}
}

func TestConvertConfigWithoutModelLeavesOpenCodeSecretEmpty(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
triggers:
  orders.created:
    command: [run]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	if got.Spec.OpenCodeSecret != "" {
		t.Errorf("openCodeSecret = %q, want empty", got.Spec.OpenCodeSecret)
	}
}

func TestConvertConfigKeepsMappedPatternFirst(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
triggers:
  orders.created:
    command: [run]
    subjects: [orders.shipped, orders.created, orders.shipped]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}

	workflow := octobaConfigWorkflow(t, got, "zon-orders-1a2b3c4d-orders-created")
	want := []string{"orders.created", "orders.shipped"}
	if len(workflow.Subjects) != len(want) {
		t.Fatalf("subjects = %v, want %v", workflow.Subjects, want)
	}
	for index, subject := range want {
		if workflow.Subjects[index] != subject {
			t.Errorf("subjects = %v, want %v", workflow.Subjects, want)
			break
		}
	}
}

func TestConvertConfigKeepsDisabledDeadLetterAsNull(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
deadLetter: orders.failed
triggers:
  orders.created:
    command: [run]
    deadLetter: null
`)

	got, err := ConvertConfig(cfg, renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}

	workflow := octobaConfigWorkflow(t, got, "zon-orders-1a2b3c4d-orders-created")
	if workflow.DeadLetter != nil {
		t.Errorf("deadLetter = %#v, want it disabled", workflow.DeadLetter)
	}
	data, err := json.Marshal(workflow)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if !strings.Contains(string(data), `"deadLetter":null`) {
		t.Errorf("workflow JSON = %s, want an explicit null dead letter", data)
	}
}

func TestConvertConfigUsesExplicitOpenCodeSecret(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
model: anthropic/claude-sonnet-5-5
triggers:
  orders.created:
    command: [run]
`)

	got, err := ConvertConfig(cfg, renderTestIdentity(), "custom-secret")
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}
	if got.Spec.OpenCodeSecret != "custom-secret" {
		t.Errorf("openCodeSecret = %q, want custom-secret", got.Spec.OpenCodeSecret)
	}
}

func TestConvertConfigSetRejectsDuplicateResourceNames(t *testing.T) {
	first := renderTestConfig(t, "first", `
namespace: shop
triggers:
  orders.created:
    command: [run]
`)
	second := renderTestConfig(t, "second", `
namespace: shop
triggers:
  billing.paid:
    command: [run]
`)
	identity := renderTestIdentity()

	_, err := ConvertConfigSet(&config.Set{Configs: []*config.Config{first, second}}, identity)
	if err == nil {
		t.Fatal("ConvertConfigSet() error = nil, want a duplicate resource error")
	}
	if !strings.Contains(err.Error(), identity.Identifier) || !strings.Contains(err.Error(), "shop") {
		t.Errorf("ConvertConfigSet() error = %v, want the duplicate name and namespace", err)
	}
}

func TestConvertConfigSetAllowsSameNameInDifferentNamespaces(t *testing.T) {
	first := renderTestConfig(t, "first", `
namespace: shop
triggers:
  orders.created:
    command: [run]
`)
	second := renderTestConfig(t, "second", `
namespace: billing
triggers:
  billing.paid:
    command: [run]
`)
	identity := renderTestIdentity()

	got, err := ConvertConfigSet(&config.Set{Configs: []*config.Config{first, second}}, identity)
	if err != nil {
		t.Fatalf("ConvertConfigSet() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ConvertConfigSet() returned %d configs, want 2", len(got))
	}
	if got[0].Namespace == got[1].Namespace {
		t.Errorf("namespaces = %q, want distinct namespaces", got[0].Namespace)
	}
}

func TestConvertConfigRejectsMissingConfig(t *testing.T) {
	if _, err := ConvertConfig(nil, renderTestIdentity()); err == nil {
		t.Fatal("ConvertConfig() error = nil, want an error")
	}
}

func TestConvertConfigCopiesSchemaDocumentsAndReferences(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, ".octoba", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(configPath), err)
	}
	contents := `namespace: shop
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
  invoice: schemas/invoice.json
triggers:
  orders.created:
    command: [run]
    input:
      schema: order
    out:
      - subject: review.created
        schema: invoice
`
	if err := os.WriteFile(configPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", configPath, err)
	}
	schemaPath := filepath.Join(root, "schemas", "invoice.json")
	if err := os.MkdirAll(filepath.Dir(schemaPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(schemaPath), err)
	}
	schemaContents := `{
  "type": "object",
  "required": ["total"],
  "properties": {"total": {"type": "number"}},
  "$defs": {"money": {"type": "number"}},
  "x-vendor": {"anything": [1, 2]}
}`
	if err := os.WriteFile(schemaPath, []byte(schemaContents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", schemaPath, err)
	}

	set, err := config.Load(root)
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	got, err := ConvertConfig(set.Configs[0], renderTestIdentity())
	if err != nil {
		t.Fatalf("ConvertConfig() error = %v", err)
	}

	documents := got.Spec.Schemas
	if len(documents) != 2 {
		t.Fatalf("schemas = %#v, want two documents", documents)
	}
	if documents["order"]["type"] != "object" {
		t.Errorf("order schema = %#v, want the inline document", documents["order"])
	}
	invoice := documents["invoice"]
	if invoice["type"] != "object" {
		t.Errorf("invoice schema = %#v, want the loaded file document", invoice)
	}
	if _, ok := invoice["$defs"]; !ok {
		t.Errorf("invoice schema = %#v, want its $defs keyword", invoice)
	}
	if _, ok := invoice["x-vendor"]; !ok {
		t.Errorf("invoice schema = %#v, want its extension keyword", invoice)
	}

	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(data), "schemas/invoice.json") {
		t.Errorf("OctobaConfig JSON = %s, want no schema file path", data)
	}

	workflow := octobaConfigWorkflow(t, got, "zon-orders-1a2b3c4d-orders-created")
	if workflow.Input == nil || workflow.Input.Schema != "order" {
		t.Errorf("workflow input = %#v, want the order schema reference", workflow.Input)
	}
	if len(workflow.Out) != 1 || workflow.Out[0].Schema != "invoice" {
		t.Errorf("workflow outputs = %#v, want the invoice schema reference", workflow.Out)
	}
}

func TestConvertConfigResolvesGitIdentity(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantName  string
		wantEmail string
	}{
		{
			name:      "defaults",
			config:    "",
			wantName:  config.DefaultGitUserName,
			wantEmail: config.DefaultGitUserEmail,
		},
		{
			name: "explicit identity",
			config: `git:
  user:
    name: octocat
    email: octocat@example.com
`,
			wantName:  "octocat",
			wantEmail: "octocat@example.com",
		},
		{
			name: "name override keeps default email",
			config: `git:
  user:
    name: octocat
`,
			wantName:  "octocat",
			wantEmail: config.DefaultGitUserEmail,
		},
		{
			name: "email override keeps default name",
			config: `git:
  user:
    email: octocat@example.com
`,
			wantName:  config.DefaultGitUserName,
			wantEmail: "octocat@example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := renderTestConfig(t, "config", "namespace: shop\n"+tt.config+`triggers:
  orders.created:
    command: [run]
`)

			got, err := ConvertConfig(cfg, renderTestIdentity())
			if err != nil {
				t.Fatalf("ConvertConfig() error = %v", err)
			}
			if got.Spec.Git == nil {
				t.Fatal("spec.git = nil, want a resolved Git identity")
			}
			if got.Spec.Git.User.Name != tt.wantName {
				t.Errorf("spec.git.user.name = %q, want %q", got.Spec.Git.User.Name, tt.wantName)
			}
			if got.Spec.Git.User.Email != tt.wantEmail {
				t.Errorf("spec.git.user.email = %q, want %q", got.Spec.Git.User.Email, tt.wantEmail)
			}
		})
	}
}

func octobaConfigWorkflow(t *testing.T, cfg *OctobaConfig, name string) OctobaWorkflow {
	t.Helper()

	for _, workflow := range cfg.Spec.Triggers {
		if workflow.Name == name {
			return workflow
		}
	}
	t.Fatalf("workflow %q not found in %#v", name, cfg.Spec.Triggers)
	return OctobaWorkflow{}
}

func octobaConfigSchedule(t *testing.T, cfg *OctobaConfig, name string) OctobaSchedule {
	t.Helper()

	for _, schedule := range cfg.Spec.Schedule {
		if schedule.Name == name {
			return schedule
		}
	}
	t.Fatalf("schedule %q not found in %#v", name, cfg.Spec.Schedule)
	return OctobaSchedule{}
}
