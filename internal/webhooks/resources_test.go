package webhooks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func TestRenderResources(t *testing.T) {
	original := `# Webhook gateway used by the end-to-end tests.
tls:
  secret: octoba-webhooks-tls
repos:
  - uri: https://github.com/zon/octoba.git
    secret: octoba-webhooks
  - uri: https://gitlab.com/zon/other
    secret: octoba-webhooks
  - uri: https://gitlab.com/zon/third
    secret: third-hook
`
	config, err := Load(writeConfig(t, original))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	nats := NATSConfig{
		URL:     "nats://nats.octoba.svc:4222",
		Secret:  "nats",
		Auth:    bootstrap.AuthToken,
		TLS:     true,
		Stream:  "orders",
		Payload: "1Mi",
	}
	resources, err := RenderResources("flows", config, nats, "ghcr.io/zon/octoba:1.0.0")
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}

	var configMap corev1.ConfigMap
	decodeResource(t, resources.ConfigMap, &configMap)
	if configMap.Name != ConfigMapName {
		t.Errorf("ConfigMap name = %q, want %q", configMap.Name, ConfigMapName)
	}
	if configMap.Namespace != "flows" {
		t.Errorf("ConfigMap namespace = %q, want %q", configMap.Namespace, "flows")
	}
	assertGatewayLabels(t, configMap.Labels, false)
	if got := configMap.Data[ConfigMapKey]; got != original {
		t.Errorf("ConfigMap %s = %q, want the original config %q", ConfigMapKey, got, original)
	}

	var deployment appsv1.Deployment
	decodeResource(t, resources.Deployment, &deployment)
	if deployment.Name != DeploymentName {
		t.Errorf("Deployment name = %q, want %q", deployment.Name, DeploymentName)
	}
	if deployment.Namespace != "flows" {
		t.Errorf("Deployment namespace = %q, want %q", deployment.Namespace, "flows")
	}
	assertGatewayLabels(t, deployment.Labels, true)
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Errorf("Deployment replicas = %v, want 1", deployment.Spec.Replicas)
	}
	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("Deployment strategy = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
	}
	if deployment.Spec.Selector == nil {
		t.Fatal("Deployment selector = nil, want a selector")
	}
	assertGatewayLabels(t, deployment.Spec.Selector.MatchLabels, true)
	assertGatewayLabels(t, deployment.Spec.Template.Labels, true)

	podSpec := deployment.Spec.Template.Spec
	if podSpec.SecurityContext == nil {
		t.Fatal("pod security context = nil, want a security context")
	}
	if podSpec.SecurityContext.RunAsNonRoot == nil || !*podSpec.SecurityContext.RunAsNonRoot {
		t.Errorf("pod runAsNonRoot = %v, want true", podSpec.SecurityContext.RunAsNonRoot)
	}
	if podSpec.SecurityContext.FSGroup == nil || *podSpec.SecurityContext.FSGroup != 65532 {
		t.Errorf("pod fsGroup = %v, want 65532", podSpec.SecurityContext.FSGroup)
	}
	if podSpec.SecurityContext.SeccompProfile == nil || podSpec.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("pod seccomp profile = %+v, want RuntimeDefault", podSpec.SecurityContext.SeccompProfile)
	}
	if len(podSpec.Containers) != 1 {
		t.Fatalf("got %d containers, want 1", len(podSpec.Containers))
	}
	container := podSpec.Containers[0]
	if container.Name != ContainerName {
		t.Errorf("container name = %q, want %q", container.Name, ContainerName)
	}
	if container.Image != "ghcr.io/zon/octoba:1.0.0" {
		t.Errorf("container image = %q, want %q", container.Image, "ghcr.io/zon/octoba:1.0.0")
	}
	if len(container.Command) != 2 || container.Command[0] != "octoba" || container.Command[1] != "gateway" {
		t.Errorf("container command = %v, want [octoba gateway]", container.Command)
	}
	if container.SecurityContext == nil {
		t.Fatal("container security context = nil, want a security context")
	}
	if container.SecurityContext.AllowPrivilegeEscalation == nil || *container.SecurityContext.AllowPrivilegeEscalation {
		t.Errorf("container allowPrivilegeEscalation = %v, want false", container.SecurityContext.AllowPrivilegeEscalation)
	}
	if container.SecurityContext.ReadOnlyRootFilesystem == nil || !*container.SecurityContext.ReadOnlyRootFilesystem {
		t.Errorf("container readOnlyRootFilesystem = %v, want true", container.SecurityContext.ReadOnlyRootFilesystem)
	}
	if capabilities := container.SecurityContext.Capabilities; capabilities == nil || len(capabilities.Drop) != 1 || capabilities.Drop[0] != "ALL" {
		t.Errorf("container capabilities = %+v, want drop ALL", capabilities)
	}
	if len(container.Ports) != 1 || container.Ports[0].ContainerPort != 8443 {
		t.Errorf("container ports = %v, want container port 8443", container.Ports)
	}
	if container.ReadinessProbe == nil || container.ReadinessProbe.HTTPGet == nil {
		t.Fatalf("container readiness probe = %+v, want an HTTP GET", container.ReadinessProbe)
	}
	if got := container.ReadinessProbe.HTTPGet.Path; got != ReadyPath {
		t.Errorf("readiness probe path = %q, want %q", got, ReadyPath)
	}
	if got := container.ReadinessProbe.HTTPGet.Port.IntValue(); got != int(ReadyPort) {
		t.Errorf("readiness probe port = %d, want %d", got, ReadyPort)
	}
	if container.ReadinessProbe.TCPSocket != nil {
		t.Errorf("container readiness probe = %+v, want no TCP socket", container.ReadinessProbe)
	}

	wantEnv := map[string]string{
		bootstrap.EnvNATSURL:        nats.URL,
		bootstrap.EnvNATSAuth:       string(nats.Auth),
		bootstrap.EnvNATSTLS:        "true",
		bootstrap.EnvNATSStream:     nats.Stream,
		bootstrap.EnvNATSMaxPayload: nats.Payload,
	}
	gotEnv := environment(container.Env)
	if len(gotEnv) != len(wantEnv) {
		t.Errorf("got %d environment variables, want %d: %v", len(gotEnv), len(wantEnv), gotEnv)
	}
	for name, want := range wantEnv {
		if got := gotEnv[name]; got != want {
			t.Errorf("environment %s = %q, want %q", name, got, want)
		}
	}

	volumes := volumesByName(podSpec.Volumes)
	configVolume, ok := volumes["config"]
	if !ok || configVolume.Projected == nil || len(configVolume.Projected.Sources) != 2 {
		t.Errorf("config volume = %+v, want a projected volume with two ConfigMap sources", configVolume)
	} else {
		webhooksSource := configVolume.Projected.Sources[0].ConfigMap
		if webhooksSource == nil || webhooksSource.Name != ConfigMapName {
			t.Errorf("config projection source = %+v, want ConfigMap %q", webhooksSource, ConfigMapName)
		}
		routesSource := configVolume.Projected.Sources[1].ConfigMap
		if routesSource == nil || routesSource.Name != RoutesConfigMapName {
			t.Errorf("routes projection source = %+v, want ConfigMap %q", routesSource, RoutesConfigMapName)
		} else if routesSource.Optional == nil || !*routesSource.Optional {
			t.Errorf("routes projection source optional = %v, want true", routesSource.Optional)
		}
	}
	natsVolume, ok := volumes["nats"]
	if !ok || natsVolume.Secret == nil || natsVolume.Secret.SecretName != nats.Secret {
		t.Errorf("NATS volume = %+v, want Secret %q", natsVolume, nats.Secret)
	} else {
		assertSecretDefaultMode(t, natsVolume.Secret)
	}
	tlsVolume, ok := volumes["tls"]
	if !ok || tlsVolume.Secret == nil || tlsVolume.Secret.SecretName != config.TLS.Secret {
		t.Errorf("TLS volume = %+v, want Secret %q", tlsVolume, config.TLS.Secret)
	} else {
		assertSecretDefaultMode(t, tlsVolume.Secret)
	}
	mounts := mountsByPath(container.VolumeMounts)
	assertMount(t, mounts, "/etc/octoba", "config")
	assertMount(t, mounts, "/etc/octoba/nats", "nats")
	assertMount(t, mounts, "/etc/octoba/tls", "tls")
	if _, ok := mounts[RoutesMountPath]; ok {
		t.Errorf("routes are mounted separately at %q, want them projected into %q", RoutesMountPath, ConfigMountPath)
	}
	assertRepoMount(t, mounts, volumes, "/etc/octoba/repos/octoba-webhooks", "octoba-webhooks")
	assertRepoMount(t, mounts, volumes, "/etc/octoba/repos/third-hook", "third-hook")

	repoMounts := 0
	for mountPath := range mounts {
		if strings.HasPrefix(mountPath, "/etc/octoba/repos/") {
			repoMounts++
		}
	}
	if repoMounts != 2 {
		t.Errorf("got %d repo Secret mounts, want 2 after deduplication: %v", repoMounts, mounts)
	}

	var service corev1.Service
	decodeResource(t, resources.Service, &service)
	if service.Name != ServiceName {
		t.Errorf("Service name = %q, want %q", service.Name, ServiceName)
	}
	if service.Namespace != "flows" {
		t.Errorf("Service namespace = %q, want %q", service.Namespace, "flows")
	}
	assertGatewayLabels(t, service.Labels, true)
	assertGatewayLabels(t, service.Spec.Selector, true)
	if len(service.Spec.Ports) != 1 {
		t.Fatalf("got %d service ports, want 1", len(service.Spec.Ports))
	}
	port := service.Spec.Ports[0]
	if port.Port != 443 {
		t.Errorf("Service port = %d, want 443", port.Port)
	}
	if got := port.TargetPort.IntValue(); got != 8443 {
		t.Errorf("Service target port = %d, want 8443", got)
	}
}

func TestRenderResourcesRejectsMissingInputs(t *testing.T) {
	config := &Config{
		TLS:   TLS{Secret: "tls"},
		Repos: []Repo{{URI: "github.com/zon/octoba", Secret: "hook"}},
	}
	nats := NATSConfig{Secret: "nats"}

	tests := []struct {
		name   string
		config *Config
		nats   NATSConfig
		image  string
		want   string
	}{
		{name: "missing config", config: nil, nats: nats, image: "octoba:1", want: "config"},
		{name: "missing image", config: config, nats: nats, image: " ", want: "image"},
		{name: "missing NATS secret", config: config, nats: NATSConfig{}, image: "octoba:1", want: "NATS secret"},
		{
			name:   "missing TLS secret",
			config: &Config{Repos: []Repo{{URI: "github.com/zon/octoba", Secret: "hook"}}},
			nats:   nats,
			image:  "octoba:1",
			want:   "TLS secret",
		},
		{
			name:   "missing repo secret",
			config: &Config{TLS: TLS{Secret: "tls"}, Repos: []Repo{{URI: "github.com/zon/octoba"}}},
			nats:   nats,
			image:  "octoba:1",
			want:   "repo secret",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := RenderResources("octoba", tt.config, tt.nats, tt.image)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RenderResources() error = %v, want it to name %q", err, tt.want)
			}
		})
	}
}

func decodeResource(t *testing.T, object, target any) {
	t.Helper()

	data, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("marshal rendered resource: %v", err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode rendered resource: %v\n%s", err, data)
	}
}

func assertGatewayLabels(t *testing.T, labels map[string]string, wantName bool) {
	t.Helper()

	if got := labels["app.kubernetes.io/managed-by"]; got != "Octoba" {
		t.Errorf("managed-by label = %q, want %q", got, "Octoba")
	}
	if got := labels["app.kubernetes.io/component"]; got != Component {
		t.Errorf("component label = %q, want %q", got, Component)
	}
	name, hasName := labels["app.kubernetes.io/name"]
	if wantName && name != Component {
		t.Errorf("name label = %q, want %q", name, Component)
	}
	if !wantName && hasName {
		t.Errorf("name label = %q, want none", name)
	}
}

func environment(env []corev1.EnvVar) map[string]string {
	values := make(map[string]string, len(env))
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	return values
}

func volumesByName(volumes []corev1.Volume) map[string]corev1.Volume {
	byName := make(map[string]corev1.Volume, len(volumes))
	for _, volume := range volumes {
		byName[volume.Name] = volume
	}
	return byName
}

func mountsByPath(mounts []corev1.VolumeMount) map[string]corev1.VolumeMount {
	byPath := make(map[string]corev1.VolumeMount, len(mounts))
	for _, mount := range mounts {
		byPath[mount.MountPath] = mount
	}
	return byPath
}

func assertMount(t *testing.T, mounts map[string]corev1.VolumeMount, path, name string) {
	t.Helper()

	mount, ok := mounts[path]
	if !ok {
		t.Fatalf("container has no %q mount", path)
	}
	if mount.Name != name {
		t.Errorf("mount %q uses volume %q, want %q", path, mount.Name, name)
	}
	if !mount.ReadOnly {
		t.Errorf("mount %q is not read-only", path)
	}
}

func assertRepoMount(t *testing.T, mounts map[string]corev1.VolumeMount, volumes map[string]corev1.Volume, path, secret string) {
	t.Helper()

	mount, ok := mounts[path]
	if !ok {
		t.Fatalf("container has no %q mount", path)
	}
	volume, ok := volumes[mount.Name]
	if !ok {
		t.Fatalf("mount %q refers to missing volume %q", path, mount.Name)
	}
	if volume.Secret == nil || volume.Secret.SecretName != secret {
		t.Errorf("volume %q = %+v, want Secret %q", mount.Name, volume.VolumeSource, secret)
	} else {
		assertSecretDefaultMode(t, volume.Secret)
	}
	if !mount.ReadOnly {
		t.Errorf("mount %q is not read-only", path)
	}
}

func assertSecretDefaultMode(t *testing.T, source *corev1.SecretVolumeSource) {
	t.Helper()

	if source.DefaultMode == nil || *source.DefaultMode != 0o400 {
		t.Errorf("secret volume default mode = %v, want 0400", source.DefaultMode)
	}
}
