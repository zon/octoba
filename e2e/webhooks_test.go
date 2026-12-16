//go:build e2e

package e2e

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	webhooksE2ERepo       = "github.com/zon/octoba-e2e"
	webhooksE2ETimeout    = 2 * time.Minute
	webhooksE2ETLSSecret  = "octoba-webhooks-tls"
	webhooksE2ERepoSecret = "octoba-webhooks"
)

func TestWebhooksOnKind(t *testing.T) {
	if e2eSetupError != "" {
		t.Skipf("end-to-end environment unavailable: %s", e2eSetupError)
	}

	ctx := context.Background()
	namespace := newTestNamespace(t, ctx)

	server := startNATS(t, natsAuth{token: "secret"})
	stream := addStream(t, server, "webhooks")
	createSecret(t, ctx, namespace, "nats", map[string][]byte{
		"token": []byte("secret"),
	})

	createWebhooksTLSSecret(t, ctx, namespace, webhooksE2ETLSSecret)
	createSecret(t, ctx, namespace, webhooksE2ERepoSecret, map[string][]byte{
		"secret": []byte("hook-secret"),
	})

	expectation := expectedBootstrap{
		namespace:       namespace,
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
	installOctoba(t, ctx, expectation, nil, &chartWebhooks{
		TLSSecret: webhooksE2ETLSSecret,
		Repos: []chartWebhookRepo{{
			URI:    webhooksE2ERepo,
			Secret: webhooksE2ERepoSecret,
		}},
	})

	assertWebhooksResources(t, ctx, namespace, expectation)
}

func webhooksConfigData() string {
	return fmt.Sprintf(`tls:
  secret: %s
repos:
  - uri: %s
    secret: %s
`, webhooksE2ETLSSecret, webhooksE2ERepo, webhooksE2ERepoSecret)
}

func createWebhooksTLSSecret(t *testing.T, ctx context.Context, namespace, name string) {
	t.Helper()

	certificate, key := webhooksCertificate(t)
	if _, err := e2eCluster.client.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			"tls.crt": certificate,
			"tls.key": key,
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create TLS Secret %q: %v", name, err)
	}
}

func webhooksCertificate(t *testing.T) ([]byte, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "webhooks.octoba-e2e.local"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"webhooks.octoba-e2e.local"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certificate, privateKey
}

// waitForWebhooksSubjects waits until the controller registers the repository
// webhook subjects on the stream.
func waitForWebhooksSubjects(t *testing.T, ctx context.Context, server *natsServer, stream string, subjects ...string) {
	t.Helper()

	connection := server.connect(t)
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, dispatchPollInterval, webhooksE2ETimeout, true, func(context.Context) (bool, error) {
		info, err := jetstream.StreamInfo(stream)
		if err != nil {
			return false, err
		}
		for _, subject := range subjects {
			if !contains(info.Config.Subjects, subject) {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("wait for stream %q subjects %v: %v", stream, subjects, err)
	}
}

func waitForWebhookRoute(
	t *testing.T,
	ctx context.Context,
	namespace, uri string,
	want []webhooks.RouteWebhook,
) {
	t.Helper()

	normalized, err := webhooks.NormalizeURI(uri)
	if err != nil {
		t.Fatalf("normalize repository URI %q: %v", uri, err)
	}
	err = wait.PollUntilContextTimeout(ctx, dispatchPollInterval, webhooksE2ETimeout, true, func(ctx context.Context) (bool, error) {
		configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, webhooks.RoutesConfigMapName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return len(want) == 0, nil
		}
		if err != nil {
			return false, err
		}
		routes, err := webhooks.ParseRoutes([]byte(configMap.Data[webhooks.RoutesConfigMapKey]))
		if err != nil {
			return false, err
		}
		for _, route := range routes {
			routeURI, err := webhooks.NormalizeURI(route.URI)
			if err != nil || routeURI != normalized {
				continue
			}
			return reflect.DeepEqual(route.Webhooks, want), nil
		}
		return len(want) == 0, nil
	})
	if err != nil {
		t.Fatalf("wait for webhook route %q in namespace %q: %v", normalized, namespace, err)
	}
}

func assertWebhooksResources(
	t *testing.T,
	ctx context.Context,
	namespace string,
	expectation expectedBootstrap,
) {
	t.Helper()

	configMap, err := e2eCluster.client.CoreV1().ConfigMaps(namespace).Get(ctx, webhooks.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks ConfigMap: %v", err)
	}
	assertWebhooksLabels(t, configMap.Labels, false)
	config, err := webhooks.LoadConfigMap(configMap)
	if err != nil {
		t.Fatalf("load webhooks ConfigMap: %v", err)
	}
	if config.TLS.Secret != webhooksE2ETLSSecret {
		t.Errorf("webhooks tls.secret = %q, want %q", config.TLS.Secret, webhooksE2ETLSSecret)
	}
	if len(config.Repos) != 1 {
		t.Fatalf("webhooks repos = %+v, want one", config.Repos)
	}
	repo := config.Repos[0]
	if repo.URI != webhooksE2ERepo || repo.Secret != webhooksE2ERepoSecret {
		t.Errorf("webhooks repo = %+v, want %s with Secret %s", repo, webhooksE2ERepo, webhooksE2ERepoSecret)
	}

	deployment, err := e2eCluster.client.AppsV1().Deployments(namespace).Get(ctx, webhooks.DeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks Deployment: %v", err)
	}
	assertWebhooksLabels(t, deployment.Labels, true)
	assertWebhooksLabels(t, deployment.Spec.Selector.MatchLabels, true)
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Errorf("webhooks Deployment replicas = %v, want 1", deployment.Spec.Replicas)
	}
	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("webhooks Deployment strategy = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
	}
	if len(deployment.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("webhooks Deployment containers = %d, want 1", len(deployment.Spec.Template.Spec.Containers))
	}

	container := deployment.Spec.Template.Spec.Containers[0]
	if container.Name != webhooks.ContainerName {
		t.Errorf("webhooks container name = %q, want %q", container.Name, webhooks.ContainerName)
	}
	if container.Image != expectation.image {
		t.Errorf("webhooks container image = %q, want %q", container.Image, expectation.image)
	}
	if strings.Join(container.Command, " ") != "octoba gateway" {
		t.Errorf("webhooks container command = %v, want [octoba gateway]", container.Command)
	}

	environment := make(map[string]string, len(container.Env))
	for _, value := range container.Env {
		environment[value.Name] = value.Value
	}
	for name, want := range map[string]string{
		bootstrap.EnvNATSURL:        expectation.natsURL,
		bootstrap.EnvNATSAuth:       expectation.auth,
		bootstrap.EnvNATSTLS:        "false",
		bootstrap.EnvNATSStream:     expectation.stream,
		bootstrap.EnvNATSMaxPayload: expectation.payload,
	} {
		if got := environment[name]; got != want {
			t.Errorf("webhooks environment %s = %q, want %q", name, got, want)
		}
	}

	volumes := webhooksVolumes(container.VolumeMounts, deployment.Spec.Template.Spec.Volumes)
	mounts := webhooksMounts(container.VolumeMounts)
	assertWebhooksProjectedConfig(t, mounts, volumes)
	assertWebhooksMount(t, mounts, volumes, webhooks.NATSSecretMountPath, "", expectation.natsSecret)
	assertWebhooksMount(t, mounts, volumes, webhooks.TLSSecretMountPath, "", webhooksE2ETLSSecret)
	assertWebhooksMount(
		t,
		mounts,
		volumes,
		webhooks.RepoSecretMountPath+"/"+webhooksE2ERepoSecret,
		"",
		webhooksE2ERepoSecret,
	)

	service, err := e2eCluster.client.CoreV1().Services(namespace).Get(ctx, webhooks.ServiceName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get webhooks Service: %v", err)
	}
	assertWebhooksLabels(t, service.Labels, true)
	assertWebhooksLabels(t, service.Spec.Selector, true)
	if len(service.Spec.Ports) != 1 {
		t.Fatalf("webhooks Service ports = %v, want one", service.Spec.Ports)
	}
	port := service.Spec.Ports[0]
	if port.Port != webhooks.ServicePort {
		t.Errorf("webhooks Service port = %d, want %d", port.Port, webhooks.ServicePort)
	}
	if got := port.TargetPort.IntValue(); got != int(webhooks.ContainerPort) {
		t.Errorf("webhooks Service target port = %d, want %d", got, webhooks.ContainerPort)
	}
}

func assertWebhooksLabels(t *testing.T, labels map[string]string, wantName bool) {
	t.Helper()

	if got := labels["app.kubernetes.io/managed-by"]; got != "Helm" {
		t.Errorf("managed-by label = %q, want Helm", got)
	}
	if got := labels["app.kubernetes.io/component"]; got != webhooks.Component {
		t.Errorf("component label = %q, want %q", got, webhooks.Component)
	}
	if wantName {
		if got := labels["app.kubernetes.io/name"]; got != webhooks.Component {
			t.Errorf("name label = %q, want %q", got, webhooks.Component)
		}
	}
}

func webhooksMounts(mounts []corev1.VolumeMount) map[string]corev1.VolumeMount {
	byPath := make(map[string]corev1.VolumeMount, len(mounts))
	for _, mount := range mounts {
		byPath[mount.MountPath] = mount
	}
	return byPath
}

func webhooksVolumes(
	mounts []corev1.VolumeMount,
	volumes []corev1.Volume,
) map[string]corev1.Volume {
	names := make(map[string]struct{}, len(mounts))
	for _, mount := range mounts {
		names[mount.Name] = struct{}{}
	}

	byName := make(map[string]corev1.Volume, len(volumes))
	for _, volume := range volumes {
		if _, ok := names[volume.Name]; ok {
			byName[volume.Name] = volume
		}
	}
	return byName
}

func assertWebhooksProjectedConfig(
	t *testing.T,
	mounts map[string]corev1.VolumeMount,
	volumes map[string]corev1.Volume,
) {
	t.Helper()

	mount, ok := mounts[webhooks.ConfigMountPath]
	if !ok {
		t.Fatalf("webhooks container has no %q mount", webhooks.ConfigMountPath)
	}
	if !mount.ReadOnly {
		t.Errorf("webhooks mount %q is not read-only", webhooks.ConfigMountPath)
	}
	volume, ok := volumes[mount.Name]
	if !ok {
		t.Fatalf("webhooks mount %q refers to missing volume %q", webhooks.ConfigMountPath, mount.Name)
	}
	if volume.Projected == nil {
		t.Fatalf("webhooks volume %q = %+v, want a projected volume", mount.Name, volume.VolumeSource)
	}
	sources := map[string]*bool{}
	for _, source := range volume.Projected.Sources {
		if source.ConfigMap != nil {
			optional := source.ConfigMap.Optional != nil && *source.ConfigMap.Optional
			sources[source.ConfigMap.Name] = &optional
		}
	}
	if optional, ok := sources[webhooks.ConfigMapName]; !ok || *optional {
		t.Errorf("webhooks config projection = %+v, want required ConfigMap %q", volume.Projected.Sources, webhooks.ConfigMapName)
	}
	if optional, ok := sources[webhooks.RoutesConfigMapName]; !ok || !*optional {
		t.Errorf("webhooks routes projection = %+v, want optional ConfigMap %q", volume.Projected.Sources, webhooks.RoutesConfigMapName)
	}
}

func assertWebhooksMount(
	t *testing.T,
	mounts map[string]corev1.VolumeMount,
	volumes map[string]corev1.Volume,
	path, configMap, secret string,
) {
	t.Helper()

	mount, ok := mounts[path]
	if !ok {
		t.Fatalf("webhooks container has no %q mount", path)
	}
	if !mount.ReadOnly {
		t.Errorf("webhooks mount %q is not read-only", path)
	}
	volume, ok := volumes[mount.Name]
	if !ok {
		t.Fatalf("webhooks mount %q refers to missing volume %q", path, mount.Name)
	}
	if configMap != "" && (volume.ConfigMap == nil || volume.ConfigMap.Name != configMap) {
		t.Errorf("webhooks volume %q = %+v, want ConfigMap %q", mount.Name, volume.VolumeSource, configMap)
	}
	if secret != "" && (volume.Secret == nil || volume.Secret.SecretName != secret) {
		t.Errorf("webhooks volume %q = %+v, want Secret %q", mount.Name, volume.VolumeSource, secret)
	}
}
