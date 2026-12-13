package apply

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConvertConfigExpandsAuthoringValues(t *testing.T) {
	cfg := renderTestConfig(t, "config", `
namespace: shop
octobaNamespace: system
image: ghcr.io/zon/octoba:1.2.3
model: anthropic/claude-sonnet-5-5
deadLetter: orders.failed
secrets:
  - shared
repos:
  - github.com/zon/octoba
  - uri: https://github.com/zon/other
    dir: other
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
	for field, want := range map[string]string{"image": "repository", "deadLetter": "subject"} {
		object, ok := spec[field].(map[string]any)
		if !ok {
			t.Fatalf("spec.%s = %#v, want an object", field, spec[field])
		}
		if object[want] == nil {
			t.Errorf("spec.%s = %#v, want the expanded %s value", field, object, want)
		}
	}
	workflows, ok := spec["workflows"].([]any)
	if !ok || len(workflows) != 1 {
		t.Fatalf("spec.workflows = %#v, want one workflow", spec["workflows"])
	}
	workflow, ok := workflows[0].(map[string]any)
	if !ok {
		t.Fatalf("workflow = %#v, want an object", workflows[0])
	}
	if _, ok := workflow["image"].(map[string]any); !ok {
		t.Errorf("workflow image = %#v, want an object", workflow["image"])
	}
	outputs, ok := workflow["out"].([]any)
	if !ok || len(outputs) != 1 {
		t.Fatalf("workflow out = %#v, want one output", workflow["out"])
	}
	if _, ok := outputs[0].(map[string]any); !ok {
		t.Errorf("output = %#v, want an object", outputs[0])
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

func TestConvertConfigRejectsMissingConfig(t *testing.T) {
	if _, err := ConvertConfig(nil, renderTestIdentity()); err == nil {
		t.Fatal("ConvertConfig() error = nil, want an error")
	}
}

func octobaConfigWorkflow(t *testing.T, cfg *OctobaConfig, name string) OctobaWorkflow {
	t.Helper()

	for _, workflow := range cfg.Spec.Workflows {
		if workflow.Name == name {
			return workflow
		}
	}
	t.Fatalf("workflow %q not found in %#v", name, cfg.Spec.Workflows)
	return OctobaWorkflow{}
}
