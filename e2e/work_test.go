//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/repository"
	"github.com/zon/octoba/internal/work"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	workE2ERepo   = "github.com/zon/octoba-work-e2e"
	workE2EConfig = "orders"
)

func TestWorkOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	ctx := context.Background()
	octobaNamespace := newTestNamespace(t, ctx)
	workflowNamespace := newTestNamespace(t, ctx)

	server := startNATS(t, natsAuth{token: "secret"})
	stream := addStream(t, server, "orders")
	createSecret(t, ctx, octobaNamespace, "nats", map[string][]byte{
		"token": []byte("secret"),
	})

	expectation := expectedBootstrap{
		namespace:       octobaNamespace,
		natsURL:         server.url,
		natsSecret:      "nats",
		auth:            "token",
		stream:          stream,
		payload:         serverPayload(t, server),
		attempts:        "5",
		dispatchTimeout: "1h",
		workflowTTL:     "168h",
		image:           e2eReleaseImage.String(),
	}
	runBootstrap(t, bootstrapArgs(expectation, server, e2eReleaseImage.repository, e2eReleaseImage.tag))

	outputFile := filepath.Join(t.TempDir(), "orders-processed.json")
	root := t.TempDir()
	writeWorkE2EFixture(t, root, workflowNamespace, octobaNamespace, stream, outputFile)
	identity, err := repository.Resolve(root, workE2ERepo)
	if err != nil {
		t.Fatalf("resolve repository: %v", err)
	}

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", workE2ERepo,
	)...)

	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(workflowNamespace).Get(ctx, "orders-created-work", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get work ConfigMap: %v", err)
	}
	configData, ok := configMap.Data[apply.WorkConfigMapKey]
	if !ok {
		t.Fatalf("work ConfigMap missing key %q", apply.WorkConfigMapKey)
	}

	secretName := apply.RenderSecretCopyName(identity.Identifier, workE2EConfig)
	copied, err := e2eCluster.client.CoreV1().Secrets(workflowNamespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get copied Secret %q: %v", secretName, err)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	sourceSubject := stream + ".created"
	published, err := jetstream.PublishMsg(&nats.Msg{
		Subject: sourceSubject,
		Header:  nats.Header{"Content-Type": {"application/json"}},
		Data:    []byte(`{"order":123}`),
	})
	if err != nil {
		t.Fatalf("publish source message: %v", err)
	}
	info, err := jetstream.StreamInfo(stream)
	if err != nil {
		t.Fatalf("read stream %q: %v", stream, err)
	}

	environment := map[string]string{
		bootstrap.EnvNATSURL:        server.url,
		bootstrap.EnvNATSAuth:       string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:        "false",
		bootstrap.EnvNATSStream:     stream,
		bootstrap.EnvNATSMaxPayload: expectation.payload,
	}
	output := &bytes.Buffer{}
	err = work.Run(ctx, work.Args{
		Stream:    stream,
		Epoch:     info.Created.Format(time.RFC3339),
		Sequence:  published.Sequence,
		Subject:   sourceSubject,
		Namespace: workflowNamespace,
		Name:      "orders-created",
	}, work.Runtime{
		ConfigPath:    writeWorkConfigFile(t, configData),
		CredentialDir: writeWorkCredentials(t, copied.Data),
		InputDir:      t.TempDir(),
		Getenv: func(name string) string {
			return environment[name]
		},
		Executable: e2eBinary,
		Stdout:     output,
		Stderr:     output,
	})
	if err != nil {
		t.Fatalf("run work: %v\n%s", err, output.String())
	}

	outputSubject := stream + ".processed"
	stored, err := jetstream.GetLastMsg(stream, outputSubject)
	if err != nil {
		t.Fatalf("read output message: %v", err)
	}
	if stored.Subject != outputSubject {
		t.Errorf("output subject = %q, want %q", stored.Subject, outputSubject)
	}
	if got := string(stored.Data); got != `{"order":123}` {
		t.Errorf("output data = %q, want %q", got, `{"order":123}`)
	}
}

func writeWorkE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace, stream, outputFile string) {
	t.Helper()

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
workflows:
  %s:
    name: orders-created
    command:
      - sh
      - -c
      - "printf '{\"order\":123}' > \"$RESULT\""
    out:
      - subject: %s
        env: RESULT
        file: %q
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag,
		stream+".created", stream+".processed", outputFile)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, workE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func writeWorkConfigFile(t *testing.T, data string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "work.yaml")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write work ConfigMap: %v", err)
	}
	return path
}

func writeWorkCredentials(t *testing.T, data map[string][]byte) string {
	t.Helper()

	dir := t.TempDir()
	for name, value := range data {
		if err := os.WriteFile(filepath.Join(dir, name), value, 0o600); err != nil {
			t.Fatalf("write NATS credential %q: %v", name, err)
		}
	}
	return dir
}
