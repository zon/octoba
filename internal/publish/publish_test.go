package publish

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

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
	return newPublishClientsWithCluster(t, "nats:\n  url: nats://nats:4222\n  auth: token\n  tls: false\n  stream: orders\nlimits:\n  natsPayload: 1M\n  dispatchAttempts: 5\n  dispatchTimeout: 1h\n  workflowTTL: 168h\n", cfgs...)
}

func newPublishClientsWithCluster(t *testing.T, clusterYAML string, cfgs ...*apply.OctobaConfig) (*fake.Clientset, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	cluster := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "octoba"},
		Data: map[string]string{
			"cluster.yaml": clusterYAML,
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
	dynamicClient.PrependReactor("create", "workflows", func(action ktesting.Action) (bool, runtime.Object, error) {
		create, ok := action.(ktesting.CreateAction)
		if !ok {
			return false, nil, nil
		}
		workflow, ok := create.GetObject().(*unstructured.Unstructured)
		if !ok {
			return false, nil, nil
		}
		if workflow.GetName() == "" {
			workflow.SetName(workflow.GetGenerateName() + "abcde")
			workflow.SetUID("workflow-uid")
		}
		return false, nil, nil
	})
	client := fake.NewSimpleClientset(cluster)
	client.PrependReactor("create", "secrets", func(action ktesting.Action) (bool, runtime.Object, error) {
		create, ok := action.(ktesting.CreateAction)
		if !ok {
			return false, nil, nil
		}
		secret, ok := create.GetObject().(*corev1.Secret)
		if !ok {
			return false, nil, nil
		}
		if secret.GetName() == "" {
			secret.SetName(secret.GetGenerateName() + "abcde")
			secret.SetUID("secret-uid")
		}
		return false, nil, nil
	})
	return client, dynamicClient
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

func workflowEnvValue(t *testing.T, workflow *unstructured.Unstructured, name string) string {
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

func workflowSecretName(t *testing.T, workflow *unstructured.Unstructured, volumeName string) string {
	t.Helper()
	volumes, ok := workflowTemplate(t, workflow)["volumes"].([]any)
	if !ok {
		t.Fatalf("workflow volumes = %v", workflowTemplate(t, workflow)["volumes"])
	}
	for _, entry := range volumes {
		volume, ok := entry.(map[string]any)
		if !ok || volume["name"] != volumeName {
			continue
		}
		secret, ok := volume["secret"].(map[string]any)
		if !ok {
			t.Fatalf("workflow volume %q has no secret: %v", volumeName, volume)
		}
		name, _ := secret["secretName"].(string)
		return name
	}
	t.Fatalf("workflow has no %q volume: %v", volumeName, volumes)
	return ""
}

func workflowVolumeMount(t *testing.T, workflow *unstructured.Unstructured, name string) map[string]any {
	t.Helper()
	mounts, ok := workflowContainer(t, workflow)["volumeMounts"].([]any)
	if !ok {
		t.Fatalf("workflow volumeMounts = %v", workflowContainer(t, workflow)["volumeMounts"])
	}
	for _, entry := range mounts {
		mount, ok := entry.(map[string]any)
		if ok && mount["name"] == name {
			return mount
		}
	}
	t.Fatalf("workflow has no %q volumeMount: %v", name, mounts)
	return nil
}

func workflowPayload(t *testing.T, client *fake.Clientset, workflow *unstructured.Unstructured) string {
	t.Helper()
	secretName := workflowSecretName(t, workflow, payloadVolumeName)
	secret, err := client.CoreV1().Secrets(workflow.GetNamespace()).Get(context.Background(), secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get payload Secret %q: %v", secretName, err)
	}
	return string(secret.Data[PayloadKey])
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
	if got := workflowPayload(t, client, workflow); got != `{"order":123}` {
		t.Errorf("workflow payload = %q, want the message", got)
	}
	if got := workflowEnvValue(t, workflow, PayloadFileEnv); got != PayloadFile {
		t.Errorf("%s = %q, want %q", PayloadFileEnv, got, PayloadFile)
	}
	payloadMount := workflowVolumeMount(t, workflow, payloadVolumeName)
	if payloadMount["mountPath"] != payloadMountPath || payloadMount["readOnly"] != true {
		t.Errorf("payload volumeMount = %v, want read-only mount at %s", payloadMount, payloadMountPath)
	}
	secretName := workflowSecretName(t, workflow, payloadVolumeName)
	secret, err := client.CoreV1().Secrets("orders").Get(context.Background(), secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get payload Secret %q: %v", secretName, err)
	}
	if len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].Name != WorkflowGenerateName+"abcde" || secret.OwnerReferences[0].UID != "workflow-uid" {
		t.Errorf("payload Secret ownerReferences = %+v, want the created Workflow", secret.OwnerReferences)
	}
	rawWorkflow, err := json.Marshal(workflow.Object)
	if err != nil {
		t.Fatalf("encode workflow: %v", err)
	}
	encodedPayload := base64.StdEncoding.EncodeToString([]byte(`{"order":123}`))
	if strings.Contains(string(rawWorkflow), `{"order":123}`) || strings.Contains(string(rawWorkflow), encodedPayload) {
		t.Errorf("workflow spec embeds the payload: %s", rawWorkflow)
	}
	container := workflowContainer(t, workflow)
	command := stringValues(container["command"])
	if len(command) != 2 || command[0] != "octoba" || command[1] != "publish-message" {
		t.Errorf("container command = %v", container["command"])
	}
	args := stringValues(container["args"])
	if len(args) != 1 || args[0] != "orders.created" {
		t.Errorf("container args = %v", container["args"])
	}
	wantImage := config.DefaultPublishImage()
	wantReference := wantImage.Repository + ":" + wantImage.Tag
	if image, _ := container["image"].(string); image != wantReference {
		t.Errorf("container image = %q, want %q", image, wantReference)
	}
	if got := workflowSecretName(t, workflow, "nats"); got != apply.NATSSecretName {
		t.Errorf("NATS secret volume = %q, want %q", got, apply.NATSSecretName)
	}
	ttl, found, err := unstructured.NestedInt64(workflow.Object, "spec", "ttlStrategy", "secondsAfterCompletion")
	if err != nil || !found || ttl != 168*60*60 {
		t.Errorf("ttl = %d, found %v, err %v", ttl, found, err)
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
	if got := workflowPayload(t, client, workflows[0]); got != "" {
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
	if len(workflows) != 1 || workflowPayload(t, client, workflows[0]) != `{"order":9}` {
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
	if secrets, err := client.CoreV1().Secrets("orders").List(context.Background(), metav1.ListOptions{}); err != nil || len(secrets.Items) != 0 {
		t.Errorf("created payload Secrets = %v, err %v, want none", secrets, err)
	}
}

func TestRunRejectsPayloadAboveKubernetesSecretLimit(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClientsWithCluster(t, "nats:\n  url: nats://nats:4222\n  auth: token\n  tls: false\n  stream: orders\nlimits:\n  natsPayload: 2Mi\n  dispatchAttempts: 5\n  dispatchTimeout: 1h\n  workflowTTL: 168h\n", cfg)

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "-"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(strings.Repeat("x", corev1.MaxSecretSize+1)),
	})
	if err == nil || !strings.Contains(err.Error(), "Secret payload limit") {
		t.Fatalf("Run() error = %v, want a Kubernetes Secret payload limit failure", err)
	}
	if workflows := createdWorkflows(t, dynamicClient); len(workflows) != 0 {
		t.Errorf("created workflows = %d, want none", len(workflows))
	}
	if secrets, err := client.CoreV1().Secrets("orders").List(context.Background(), metav1.ListOptions{}); err != nil || len(secrets.Items) != 0 {
		t.Errorf("created payload Secrets = %v, err %v, want none", secrets, err)
	}
}

func TestRunDeletesPayloadSecretWhenWorkflowCreationFails(t *testing.T) {
	cfg := testPublishConfig(publishTrigger("orders-created", "orders.created"))
	client, dynamicClient := newPublishClients(t, cfg)
	dynamicClient.PrependReactor("create", "workflows", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("workflow creation failed")
	})

	err := Run(Args{Namespace: "orders", Subject: "orders.created", File: "-"}, Runtime{
		Client:  client,
		Dynamic: dynamicClient,
		Stdin:   strings.NewReader(`{"order":1}`),
	})
	if err == nil || !strings.Contains(err.Error(), "workflow creation failed") {
		t.Fatalf("Run() error = %v, want the Workflow creation failure", err)
	}
	if secrets, err := client.CoreV1().Secrets("orders").List(context.Background(), metav1.ListOptions{}); err != nil || len(secrets.Items) != 0 {
		t.Errorf("payload Secrets = %v, err %v, want the failed Workflow's Secret deleted", secrets, err)
	}
}

type publishTestFilesystem struct {
	files map[string][]byte
}

func (f publishTestFilesystem) ReadFile(name string) ([]byte, error) {
	data, ok := f.files[name]
	if !ok {
		return nil, &publishTestFileError{name: name}
	}
	return data, nil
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
		Connect: func(work.Settings, *corev1.Secret) (MessageClient, error) {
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

func TestRunMessagePublishesPayload(t *testing.T) {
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
	err := RunMessage(context.Background(), "orders.created", []byte(`{"order":1}`), MessageRuntime{
		Getenv:        func(name string) string { return env[name] },
		CredentialDir: dir,
		Connect: func(work.Settings, *corev1.Secret) (MessageClient, error) {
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
