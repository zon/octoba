//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	"github.com/zon/octoba/internal/work"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	webhookWorkE2EConfig   = "config"
	webhookWorkE2EName     = "webhook-push"
	webhookWorkE2ESubject  = "github.zon/octoba-e2e.push"
	webhookWorkE2EOutput   = "github.zon/octoba-e2e.processed"
	webhookWorkE2ESecret   = "hook-secret"
	webhookWorkE2EDelivery = "delivery-e2e"
)

func TestWebhookWorkflowOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	ctx := context.Background()
	octobaNamespace := newTestNamespace(t, ctx)
	workflowNamespace := newTestNamespace(t, ctx)

	server := startNATS(t, natsAuth{token: "secret"})
	stream := addStream(t, server, "webhooks")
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
		attempts:        5,
		dispatchTimeout: "1h",
		workflowTTL:     "168h",
		image:           e2eReleaseImage.String(),
	}
	installOctoba(t, ctx, expectation, []string{workflowNamespace}, nil)

	outputFile := filepath.Join(t.TempDir(), "processed.json")
	root := t.TempDir()
	writeWebhookWorkE2EFixture(t, root, workflowNamespace, octobaNamespace, outputFile)

	runOctoba(t, root, repositoryApplyTimeout, withContext(
		"apply",
		"--repo", webhooksE2ERepo,
	)...)

	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	credentialDir := filepath.Join(dir, "nats")
	tlsDir := filepath.Join(dir, "tls")
	secretDir := filepath.Join(dir, "repos")
	writeWebhookWorkConfig(t, configDir)
	writeWebhookWorkRoutes(t, configDir)
	writeWebhookWorkCredential(t, credentialDir)
	writeWebhookWorkTLS(t, tlsDir)
	writeWebhookWorkRepoSecret(t, secretDir)

	url := startWebhookWorkGateway(t, server, stream, expectation.payload, configDir, credentialDir, tlsDir, secretDir)

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	headers := map[string]string{
		"X-GitHub-Event":                         "push",
		"X-GitHub-Delivery":                      webhookWorkE2EDelivery,
		"X-GitHub-Hook-ID":                       "hook-1",
		"X-GitHub-Hook-Installation-Target-ID":   "target-1",
		"X-GitHub-Hook-Installation-Target-Type": "Repository",
		"Content-Type":                           "application/json",
		"User-Agent":                             "GitHub-Hookshot/e2e",
		"X-Not-Forwarded":                        "drop-me",
	}
	body := []byte(`{"repository":{"html_url":"https://github.com/zon/octoba-e2e"},"ref":"refs/heads/main"}`)
	if status := postSignedWebhook(t, url, webhookWorkE2ESecret, body, headers); status != http.StatusAccepted {
		t.Fatalf("webhook status = %d, want %d", status, http.StatusAccepted)
	}

	stored := getWebhookWorkMessage(t, jetstream, stream, webhookWorkE2ESubject)
	if !bytes.Equal(stored.Data, body) {
		t.Errorf("stored body = %q, want %q", stored.Data, body)
	}
	for name, want := range headers {
		if name == "X-Not-Forwarded" {
			if got := stored.Header.Get(name); got != "" {
				t.Errorf("stored header %s = %q, want it dropped", name, got)
			}
			continue
		}
		if got := stored.Header.Get(name); got != want {
			t.Errorf("stored header %s = %q, want %q", name, got, want)
		}
	}
	if got := stored.Header.Get(nats.MsgIdHdr); got == "" {
		t.Errorf("%s is empty, want an id from the delivery and subject", nats.MsgIdHdr)
	}

	before := streamMessageCount(t, jetstream, stream)
	repeatBody := []byte(`{"repository":{"html_url":"https://github.com/zon/octoba-e2e"},"ref":"refs/heads/other"}`)
	if status := postSignedWebhook(t, url, webhookWorkE2ESecret, repeatBody, headers); status != http.StatusAccepted {
		t.Fatalf("repeated webhook status = %d, want %d", status, http.StatusAccepted)
	}
	if after := streamMessageCount(t, jetstream, stream); after != before {
		t.Errorf("stream messages after repeated delivery = %d, want %d", after, before)
	}
	repeated := getWebhookWorkMessage(t, jetstream, stream, webhookWorkE2ESubject)
	if !bytes.Equal(repeated.Data, body) {
		t.Errorf("stored body after repeated delivery = %q, want %q", repeated.Data, body)
	}

	runRenderedWebhookWork(t, ctx, server, stream, workflowNamespace, expectation.payload, stored)
}

func writeWebhookWorkE2EFixture(t *testing.T, root, workflowNamespace, octobaNamespace, outputFile string) {
	t.Helper()

	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: %s
  tag: %q
webhooks:
  %s:
    events: [push]
triggers:
  %s:
    name: %s
    command:
      - sh
      - -c
      - |
        printf '{"webhook":"processed"}' > "$OUTPUT_GITHUB_ZON_OCTOBA_E2E_PROCESSED"
    out:
      - subject: %s
        file: %q
`, workflowNamespace, octobaNamespace, e2eWorkImage.repository, e2eWorkImage.tag, webhookWorkE2ESubject, webhookWorkE2ESubject, webhookWorkE2EName, webhookWorkE2EOutput, outputFile)

	dir := filepath.Join(root, ".octoba")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, webhookWorkE2EConfig+".yaml"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
}

func writeWebhookWorkConfig(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create webhooks config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "webhooks.yaml"), []byte(webhooksConfigData()), 0o600); err != nil {
		t.Fatalf("write webhooks config: %v", err)
	}
}

func writeWebhookWorkRoutes(t *testing.T, dir string) {
	t.Helper()

	data, err := webhooks.MarshalRoutes([]webhooks.Route{{
		URI: webhooksE2ERepo,
		Webhooks: []webhooks.RouteWebhook{{
			Subject: webhookWorkE2ESubject,
			Events:  []string{"push"},
		}},
	}})
	if err != nil {
		t.Fatalf("encode webhook routes: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create routes config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, webhooks.RoutesFilename), data, 0o600); err != nil {
		t.Fatalf("write webhook routes: %v", err)
	}
}

func writeWebhookWorkCredential(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create NATS credential directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("secret"), 0o600); err != nil {
		t.Fatalf("write NATS credential: %v", err)
	}
}

func writeWebhookWorkTLS(t *testing.T, dir string) {
	t.Helper()

	certificate, key := webhooksCertificate(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create TLS directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls.crt"), certificate, 0o600); err != nil {
		t.Fatalf("write TLS certificate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls.key"), key, 0o600); err != nil {
		t.Fatalf("write TLS key: %v", err)
	}
}

func writeWebhookWorkRepoSecret(t *testing.T, dir string) {
	t.Helper()

	path := filepath.Join(dir, webhooksE2ERepoSecret)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("create repo Secret directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "secret"), []byte(webhookWorkE2ESecret), 0o600); err != nil {
		t.Fatalf("write repo Secret: %v", err)
	}
}

func startWebhookWorkGateway(
	t *testing.T,
	server *natsServer,
	stream, payload, configDir, credentialDir, tlsDir, secretDir string,
) string {
	t.Helper()

	address := freeWebhookWorkAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	command := exec.CommandContext(ctx, e2eBinary,
		"gateway",
		"--config-dir", configDir,
		"--credential-dir", credentialDir,
		"--tls-dir", tlsDir,
		"--secret-dir", secretDir,
		"--listen", address,
	)
	command.Env = webhookWorkGatewayEnvironment(server, stream, payload)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output

	if err := command.Start(); err != nil {
		cancel()
		t.Fatalf("start gateway: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = command.Wait()
	})

	url := "https://" + address
	if !waitForWebhookWorkGateway(url) {
		cancel()
		_ = command.Wait()
		t.Fatalf("gateway did not start\n%s", output.String())
	}
	return url
}

func freeWebhookWorkAddress(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find gateway address: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("release gateway address: %v", err)
	}
	return address
}

func webhookWorkGatewayEnvironment(server *natsServer, stream, payload string) []string {
	overrides := map[string]string{
		bootstrap.EnvNATSURL:        server.url,
		bootstrap.EnvNATSAuth:       string(bootstrap.AuthToken),
		bootstrap.EnvNATSTLS:        "false",
		bootstrap.EnvNATSStream:     stream,
		bootstrap.EnvNATSMaxPayload: payload,
	}

	environment := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		name, _, found := strings.Cut(entry, "=")
		if found {
			if _, replaced := overrides[name]; replaced {
				continue
			}
		}
		environment = append(environment, entry)
	}
	for name, value := range overrides {
		environment = append(environment, name+"="+value)
	}
	return environment
}

func waitForWebhookWorkGateway(url string) bool {
	client := &http.Client{
		Timeout: 500 * time.Millisecond,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get(url)
		if err == nil {
			_ = response.Body.Close()
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func postSignedWebhook(t *testing.T, url, secret string, body []byte, headers map[string]string) int {
	t.Helper()

	request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create webhook request: %v", err)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("X-Hub-Signature-256", webhookWorkSignature(secret, body))

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("send webhook request: %v", err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func webhookWorkSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func getWebhookWorkMessage(t *testing.T, jetstream nats.JetStreamContext, stream, subject string) *nats.RawStreamMsg {
	t.Helper()

	message, err := jetstream.GetLastMsg(stream, subject)
	if err != nil {
		t.Fatalf("read stream %q subject %q: %v", stream, subject, err)
	}
	return message
}

func streamMessageCount(t *testing.T, jetstream nats.JetStreamContext, stream string) uint64 {
	t.Helper()

	info, err := jetstream.StreamInfo(stream)
	if err != nil {
		t.Fatalf("read stream %q: %v", stream, err)
	}
	return info.State.Msgs
}

func runRenderedWebhookWork(
	t *testing.T,
	ctx context.Context,
	server *natsServer,
	stream, namespace string,
	payload string,
	source *nats.RawStreamMsg,
) {
	t.Helper()

	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(
		ctx,
		webhookWorkE2EName+"-work",
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get work ConfigMap: %v", err)
	}
	configData, ok := configMap.Data[apply.WorkConfigMapKey]
	if !ok {
		t.Fatalf("work ConfigMap missing key %q", apply.WorkConfigMapKey)
	}

	copied, err := e2eCluster.client.CoreV1().Secrets(namespace).Get(ctx, apply.NATSSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get chart NATS Secret %q: %v", apply.NATSSecretName, err)
	}

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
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
		bootstrap.EnvNATSMaxPayload: payload,
	}
	output := &bytes.Buffer{}
	err = work.Run(ctx, work.Args{
		Stream:    stream,
		Epoch:     info.Created.Format(time.RFC3339),
		Sequence:  source.Sequence,
		Subject:   source.Subject,
		Namespace: namespace,
		Name:      webhookWorkE2EName,
	}, work.Runtime{
		ConfigPath:    writeWorkConfigFile(t, configData),
		CredentialDir: writeWorkCredentials(t, copied.Data),
		InputDir:      t.TempDir(),
		WorkspaceDir:  t.TempDir(),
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

	stored := getWebhookWorkMessage(t, jetstream, stream, webhookWorkE2EOutput)
	if stored.Subject != webhookWorkE2EOutput {
		t.Errorf("output subject = %q, want %q", stored.Subject, webhookWorkE2EOutput)
	}
	if got := string(stored.Data); got != `{"webhook":"processed"}` {
		t.Errorf("output data = %q, want %q", got, `{"webhook":"processed"}`)
	}
}
