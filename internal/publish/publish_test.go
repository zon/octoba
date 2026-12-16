package publish

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/work"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

var (
	testOctobaConfigResource = schema.GroupVersionResource{
		Group:    "octoba.io",
		Version:  "v1alpha1",
		Resource: "octobaconfigs",
	}
	testWorkflowResource = schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "workflows",
	}
)

func testPublishConfig(triggers ...apply.OctobaTrigger) *apply.OctobaConfig {
	return &apply.OctobaConfig{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apply.OctobaConfigAPIVersion,
			Kind:       apply.OctobaConfigKind,
		},
		ObjectMeta: metav1.ObjectMeta{Name: "repo-12345678", Namespace: "orders"},
		Spec: apply.OctobaConfigSpec{
			OctobaNamespace: "octoba",
			Image:           &config.Image{Repository: "ghcr.io/zon/work", Tag: "1.0.0"},
			Triggers:        triggers,
		},
	}
}

func publishTrigger(name string, subjects ...string) apply.OctobaTrigger {
	return apply.OctobaTrigger{Name: name, Subjects: subjects, Command: []string{"run"}}
}

func newPublishClients(t *testing.T, cfgs ...*apply.OctobaConfig) (*fake.Clientset, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	cluster := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "octoba"},
		Data: map[string]string{
			"cluster.yaml": "nats:\n  url: nats://nats:4222\n  auth: token\n  tls: false\n  stream: orders\nlimits:\n  natsPayload: 1M\n  dispatchAttempts: 5\n  dispatchTimeout: 1h\n  workflowTTL: 168h\n",
		},
	}
	objects := []runtime.Object{}
	for _, cfg := range cfgs {
		object, err := publishConfigObject(t, cfg)
		if err != nil {
			t.Fatalf("encode test OctobaConfig: %v", err)
		}
		objects = append(objects, object)
	}
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			testOctobaConfigResource: "OctobaConfigList",
			testWorkflowResource:     "WorkflowList",
		},
		objects...,
	)
	return fake.NewSimpleClientset(cluster), dynamicClient
}

func publishConfigObject(t *testing.T, cfg *apply.OctobaConfig) (*unstructured.Unstructured, error) {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	result := &unstructured.Unstructured{Object: object}
	result.SetAPIVersion(apply.OctobaConfigAPIVersion)
	result.SetKind(apply.OctobaConfigKind)
	return result, nil
}

func createdWorkflows(t *testing.T, dynamicClient *dynamicfake.FakeDynamicClient) []*unstructured.Unstructured {
	t.Helper()
	var workflows []*unstructured.Unstructured
	for _, action := range dynamicClient.Actions() {
		if action.GetVerb() != "create" || action.GetResource().Resource != "workflows" {
			continue
		}
		create, ok := action.(ktesting.CreateAction)
		if !ok {
			t.Fatalf("workflow create action = %T", action)
		}
		workflow, ok := create.GetObject().(*unstructured.Unstructured)
		if !ok {
			t.Fatalf("created workflow object = %T", create.GetObject())
		}
		workflows = append(workflows, workflow)
	}
	return workflows
}

func workflowTemplate(t *testing.T, workflow *unstructured.Unstructured) map[string]any {
	t.Helper()
	templates, found, err := unstructured.NestedSlice(workflow.Object, "spec", "templates")
	if err != nil || !found || len(templates) == 0 {
		t.Fatalf("workflow templates = %v, found %v, err %v", templates, found, err)
	}
	template, ok := templates[0].(map[string]any)
	if !ok {
		t.Fatalf("workflow template = %T", templates[0])
	}
	return template
}

func workflowContainer(t *testing.T, workflow *unstructured.Unstructured) map[string]any {
	t.Helper()
	container, ok := workflowTemplate(t, workflow)["container"].(map[string]any)
	if !ok {
		t.Fatal("workflow template has no container")
	}
	return container
}

func stringValues(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil
		}
		values = append(values, text)
	}
	return values
}

func workflowEnv(t *testing.T, workflow *unstructured.Unstructured, name string) string {
	t.Helper()
	env, ok := workflowContainer(t, workflow)["env"].([]any)
	if !ok {
		t.Fatal("workflow container has no env")
	}
	for _, entry := range env {
		values, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if values["name"] == name {
			value, _ := values["value"].(string)
			return value
		}
	}
	t.Fatalf("workflow env has no %s: %v", name, env)
	return ""
}

func workflowPayload(t *testing.T, workflow *unstructured.Unstructured) string {
	t.Helper()
	value := workflowEnv(t, workflow, PayloadEnv)
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatalf("decode payload %q: %v", value, err)
	}
	return string(decoded)
}

func TestRunPostsWorkflowThatPublishesMessage(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.*"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "-"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 {
		t.Fatalf("created workflows = %d, want 1", len(workflows))
	}
	workflow := workflows[0]
	if got := workflow.GetNamespace(); got != "orders" {
		t.Errorf("workflow namespace = %q, want orders", got)
	}
	if got := workflow.GetGenerateName(); got != WorkflowGenerateName {
		t.Errorf("workflow generateName = %q, want %q", got, WorkflowGenerateName)
	}
	if got := workflowPayload(t, workflow); got != `{"order":123}` {
		t.Errorf("workflow payload = %q, want the message", got)
	}
	container := workflowContainer(t, workflow)
	command := stringValues(container["command"])
	if len(command) != 2 || command[0] != "octoba" || command[1] != "publish-message" {
		t.Errorf("container command = %v", container["command"])
	}
	if got := workflowEnv(t, workflow, SubjectEnv); got != "orders.created" {
		t.Errorf("workflow subject = %q, want orders.created", got)
	}
	if args := stringValues(container["args"]); len(args) != 0 {
		t.Errorf("container args = %v, want none", container["args"])
	}
	wantImage := config.DefaultPublishImage()
	wantReference := wantImage.Repository + ":" + wantImage.Tag
	if image, _ := container["image"].(string); image != wantReference {
		t.Errorf("container image = %q, want %q", image, wantReference)
	}
	volumes, ok := workflowTemplate(t, workflow)["volumes"].([]any)
	if !ok || len(volumes) == 0 {
		t.Fatalf("workflow volumes = %v", workflowTemplate(t, workflow)["volumes"])
	}
	volume, _ := volumes[0].(map[string]any)
	secretConfig, _ := volume["secret"].(map[string]any)
	if secretConfig["secretName"] != apply.NATSSecretName {
		t.Errorf("NATS secret volume = %v", volume)
	}
	ttl, found, err := unstructured.NestedInt64(workflow.Object, "spec", "ttlStrategy", "secondsAfterCompletion")
	if err != nil || !found || ttl != 168*60*60 {
		t.Errorf("ttl = %d, found %v, err %v", ttl, found, err)
	}
}

func TestRunPassesLeadingDashSubjectThroughEnvironment(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "-orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "-orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 {
		t.Fatalf("created workflows = %d, want 1", len(workflows))
	}
	if got := workflowEnv(t, workflows[0], SubjectEnv); got != "-orders.created" {
		t.Errorf("workflow subject = %q, want -orders.created", got)
	}
}

func TestRunUsesConfiguredPublishImage(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	cfg.Spec.PublishImage = &config.Image{Repository: "ghcr.io/zon/octoba", Tag: "9.9.9"}
	cfg.Spec.Triggers[0].Image = &config.Image{Repository: "ghcr.io/zon/worker", Tag: "v2"}
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 {
		t.Fatalf("created workflows = %d, want 1", len(workflows))
	}
	if image, _ := workflowContainer(t, workflows[0])["image"].(string); image != "ghcr.io/zon/octoba:9.9.9" {
		t.Errorf("container image = %q, want ghcr.io/zon/octoba:9.9.9", image)
	}
}

func TestRunRejectsConflictingPublishImageAcrossMatches(t *testing.T) {
	first := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	first.Name = "repo-11111111"
	first.Spec.PublishImage = &config.Image{Repository: "ghcr.io/zon/octoba", Tag: "1.0.0"}
	second := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	second.Name = "repo-22222222"
	second.Spec.PublishImage = &config.Image{Repository: "ghcr.io/zon/octoba", Tag: "2.0.0"}
	client, dynamicClient := newPublishClients(t, first, second)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a publishImage conflict")
	}
	for _, want := range []string{"orders.created", first.Name, second.Name, "publishImage"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsConflictingOctobaNamespaceAcrossMatches(t *testing.T) {
	first := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	first.Name = "repo-11111111"
	second := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	second.Name = "repo-22222222"
	second.Spec.OctobaNamespace = "other"
	client, dynamicClient := newPublishClients(t, first, second)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an octobaNamespace conflict")
	}
	for _, want := range []string{"orders.created", first.Name, second.Name, "octobaNamespace"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunAllowsMatchingConfigsWithSamePublishSettings(t *testing.T) {
	first := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	first.Name = "repo-11111111"
	second := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	second.Name = "repo-22222222"
	client, dynamicClient := newPublishClients(t, first, second)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 {
		t.Fatalf("created workflows = %d, want 1", len(workflows))
	}
}

func TestRunOmitsPayloadWhenFileIsAbsent(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 {
		t.Fatalf("created workflows = %d, want 1", len(workflows))
	}
	if got := workflowPayload(t, workflows[0]); got != "" {
		t.Errorf("workflow payload = %q, want empty", got)
	}
}

func TestRunReadsPayloadFile(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "message.json"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Filesystem: publishTestFilesystem{files: map[string][]byte{
			"message.json": []byte(`{"order":9}`),
		}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	workflows := createdWorkflows(t, dynamicClient)
	if len(workflows) != 1 || workflowPayload(t, workflows[0]) != `{"order":9}` {
		t.Errorf("workflow payload missing or wrong: %v", workflows)
	}
}

func TestRunFailsWhenInputRequiresSchemaBeforeCreatingWorkflow(t *testing.T) {
	cfg := testPublishConfig(apply.OctobaTrigger{
		Name:     "update-dependency",
		Subjects: []string{"dependencies.outdated"},
		Input:    &config.Input{Schema: "outdated-dependency"},
		Command:  []string{"run"},
	})
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "dependencies.outdated"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(`{"name":"foo","version":"1"}`),
	})
	if err == nil {
		t.Fatal("Run() error = nil, want an input schema failure")
	}
	for _, want := range []string{"dependencies.outdated", "update-dependency", "outdated-dependency"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsEmptyPayloadWhenInputRequired(t *testing.T) {
	cfg := testPublishConfig(apply.OctobaTrigger{
		Name:     "orders-created",
		Subjects: []string{"orders.created"},
		Input:    &config.Input{},
		Command:  []string{"run"},
	})
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err == nil {
		t.Fatal("Run() error = nil, want a required input failure")
	}
	if !strings.Contains(err.Error(), "input") {
		t.Errorf("error = %q, want it to name input", err)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsInvalidSubject(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-any", "orders.*"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.*"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err == nil || !strings.Contains(err.Error(), "literal") {
		t.Fatalf("Run() error = %v, want a literal subject failure", err)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsUnknownSubject(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.deleted"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
	})
	if err == nil || !strings.Contains(err.Error(), "orders.deleted") {
		t.Fatalf("Run() error = %v, want an unknown subject failure", err)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsPayloadAboveLimit(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "-"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(strings.Repeat("x", 2*1024*1024)),
	})
	if err == nil || !strings.Contains(err.Error(), "payload limit") {
		t.Fatalf("Run() error = %v, want a payload limit failure", err)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsOversizedStdinWithoutReadingAllInput(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)
	reader := &publishCountingReader{remaining: 4 * 1024 * 1024}

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "-"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   reader,
	})
	if err == nil || !strings.Contains(err.Error(), "payload limit") {
		t.Fatalf("Run() error = %v, want a payload limit failure", err)
	}
	if reader.read > 1_000_001 {
		t.Errorf("read %d bytes, want at most the payload limit plus one", reader.read)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

func TestRunRejectsOversizedFileWithoutReadingAllInput(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)
	reader := &publishCountingReader{remaining: 4 * 1024 * 1024}

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "message.json"}, Runtime{
		Client:     client,
		Dynamic:    dynamicClient,
		Filesystem: publishOpenFilesystem{reader: reader},
	})
	if err == nil || !strings.Contains(err.Error(), "payload limit") {
		t.Fatalf("Run() error = %v, want a payload limit failure", err)
	}
	if reader.read > 1_000_001 {
		t.Errorf("read %d bytes, want at most the payload limit plus one", reader.read)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
}

type publishCountingReader struct {
	remaining int
	read      int
}

func (r *publishCountingReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if len(p) > r.remaining {
		p = p[:r.remaining]
	}
	for index := range p {
		p[index] = 'x'
	}
	r.remaining -= len(p)
	r.read += len(p)
	return len(p), nil
}

type publishOpenFilesystem struct {
	reader io.Reader
}

func (f publishOpenFilesystem) Open(name string) (io.ReadCloser, error) {
	if name != "message.json" {
		return nil, &publishTestFileError{name: name}
	}
	return io.NopCloser(f.reader), nil
}

type publishTestFilesystem struct {
	files map[string][]byte
}

func (f publishTestFilesystem) Open(name string) (io.ReadCloser, error) {
	data, ok := f.files[name]
	if !ok {
		return nil, &publishTestFileError{name: name}
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

type publishTestFileError struct{ name string }

func (e *publishTestFileError) Error() string { return "open " + e.name + ": no such file" }

type fakeMessageClient struct {
	messages []*nats.Msg
	err      error
	closed   bool
}

func (c *fakeMessageClient) PublishMsg(message *nats.Msg, _ ...nats.PubOpt) (*nats.PubAck, error) {
	c.messages = append(c.messages, message)
	return &nats.PubAck{}, c.err
}

func (c *fakeMessageClient) Close() { c.closed = true }

func TestSendPublishesEmptyPayload(t *testing.T) {
	dir := t.TempDir()
	if err := writeCredential(t, dir, "token", "secret"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		bootstrap.EnvNATSURL:    "nats://nats:4222",
		bootstrap.EnvNATSAuth:   string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:    "false",
		bootstrap.EnvNATSStream: "orders",
	}
	fakeClient := &fakeMessageClient{}
	err := Send(context.Background(), "orders.created", nil, MessageRuntime{
		Getenv:        func(name string) string { return env[name] },
		CredentialDir: dir,
		Connect: func(context.Context, work.Settings, *corev1.Secret) (MessageClient, error) {
			return fakeClient, nil
		},
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if len(fakeClient.messages) != 1 {
		t.Fatalf("published messages = %d, want 1", len(fakeClient.messages))
	}
	if fakeClient.messages[0].Subject != "orders.created" || len(fakeClient.messages[0].Data) != 0 {
		t.Errorf("published message = %+v, want empty body on orders.created", fakeClient.messages[0])
	}
	if !fakeClient.closed {
		t.Error("NATS client was not closed")
	}
}

func TestSendStopsConnectingWhenContextEnds(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()

	dir := t.TempDir()
	if err := writeCredential(t, dir, "token", "secret"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		bootstrap.EnvNATSURL:    "nats://" + address,
		bootstrap.EnvNATSAuth:   string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:    "false",
		bootstrap.EnvNATSStream: "orders",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	started := time.Now()
	err = Send(ctx, "orders.created", nil, MessageRuntime{
		Getenv:        func(name string) string { return env[name] },
		CredentialDir: dir,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Send() took %s, want it to stop when the context ends", elapsed)
	}
}

func TestSendPassesContextToConnect(t *testing.T) {
	dir := t.TempDir()
	if err := writeCredential(t, dir, "token", "secret"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		bootstrap.EnvNATSURL:    "nats://nats:4222",
		bootstrap.EnvNATSAuth:   string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:    "false",
		bootstrap.EnvNATSStream: "orders",
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fakeClient := &fakeMessageClient{}
	err := Send(ctx, "orders.created", nil, MessageRuntime{
		Getenv:        func(name string) string { return env[name] },
		CredentialDir: dir,
		Connect: func(connectCtx context.Context, _ work.Settings, _ *corev1.Secret) (MessageClient, error) {
			if !errors.Is(connectCtx.Err(), context.Canceled) {
				t.Errorf("Connect context error = %v, want context.Canceled", connectCtx.Err())
			}
			return fakeClient, nil
		},
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
}

func TestRunMessageDecodesPayload(t *testing.T) {
	dir := t.TempDir()
	if err := writeCredential(t, dir, "token", "secret"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		bootstrap.EnvNATSURL:    "nats://nats:4222",
		bootstrap.EnvNATSAuth:   string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:    "false",
		bootstrap.EnvNATSStream: "orders",
	}
	fakeClient := &fakeMessageClient{}
	err := RunMessage(context.Background(), "orders.created", encodePayload([]byte(`{"order":1}`)), MessageRuntime{
		Getenv:        func(name string) string { return env[name] },
		CredentialDir: dir,
		Connect: func(context.Context, work.Settings, *corev1.Secret) (MessageClient, error) {
			return fakeClient, nil
		},
	})
	if err != nil {
		t.Fatalf("RunMessage() error = %v", err)
	}
	if len(fakeClient.messages) != 1 || string(fakeClient.messages[0].Data) != `{"order":1}` {
		t.Errorf("published messages = %+v", fakeClient.messages)
	}
}

func writeCredential(t *testing.T, dir, name, value string) error {
	t.Helper()
	return os.WriteFile(dir+"/"+name, []byte(value), 0o644)
}
