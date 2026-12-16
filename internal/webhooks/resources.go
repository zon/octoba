package webhooks

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/zon/octoba/internal/bootstrap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	// Component is the component label for the webhook gateway resources.
	Component = "webhooks"
	// ConfigMapName is the name of the webhook gateway ConfigMap.
	ConfigMapName = "webhooks"
	// ConfigMapKey holds the original webhooks config in the ConfigMap.
	ConfigMapKey = "webhooks.yaml"
	// DeploymentName is the name of the webhook gateway Deployment.
	DeploymentName = "webhooks"
	// ServiceName is the name of the webhook gateway Service.
	ServiceName = "webhooks"
	// ContainerName is the name of the webhook gateway container.
	ContainerName = "webhooks"

	// ConfigMountPath is where the config ConfigMap is mounted.
	ConfigMountPath = "/etc/octoba"
	// RoutesMountPath is where the routes ConfigMap is mounted.
	RoutesMountPath = "/etc/octoba/routes.yaml"
	// NATSSecretMountPath is where the cluster NATS Secret is mounted.
	NATSSecretMountPath = "/etc/octoba/nats"
	// TLSSecretMountPath is where the TLS Secret is mounted.
	TLSSecretMountPath = "/etc/octoba/tls"
	// RepoSecretMountPath is the directory holding the repo Secret mounts.
	RepoSecretMountPath = "/etc/octoba/repos"

	// ContainerPort is the HTTPS port the gateway listens on.
	ContainerPort int32 = 8443
	// ServicePort is the HTTPS port the Service exposes.
	ServicePort int32 = 443
)

const (
	configVolumeName = "config"
	natsVolumeName   = "nats"
	tlsVolumeName    = "tls"
	repoVolumePrefix = "repo-"
)

// NATSConfig is the cluster NATS configuration rendered into the gateway environment.
type NATSConfig struct {
	URL     string
	Secret  string
	Auth    bootstrap.AuthMethod
	TLS     bool
	Stream  string
	Payload string
}

// Resources are the Kubernetes objects that deploy the webhook gateway.
type Resources struct {
	ConfigMap  *corev1.ConfigMap
	Deployment *appsv1.Deployment
	Service    *corev1.Service
}

// RenderResources renders the webhook gateway ConfigMap, Deployment, and Service.
func RenderResources(namespace string, config *Config, nats NATSConfig, image string) (*Resources, error) {
	configMap, err := RenderConfigMap(namespace, config)
	if err != nil {
		return nil, err
	}
	deployment, err := RenderDeployment(namespace, config, nats, image)
	if err != nil {
		return nil, err
	}
	return &Resources{
		ConfigMap:  configMap,
		Deployment: deployment,
		Service:    RenderService(namespace),
	}, nil
}

// RenderConfigMap renders the webhook gateway ConfigMap with the original config.
func RenderConfigMap(namespace string, config *Config) (*corev1.ConfigMap, error) {
	if config == nil {
		return nil, fmt.Errorf("render webhooks ConfigMap: config is nil")
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ConfigMapName,
			Namespace: namespace,
			Labels:    resourceLabels(),
		},
		Data: map[string]string{ConfigMapKey: string(config.Raw)},
	}, nil
}

// RenderDeployment renders the webhook gateway Deployment.
func RenderDeployment(namespace string, config *Config, nats NATSConfig, image string) (*appsv1.Deployment, error) {
	if config == nil {
		return nil, fmt.Errorf("render webhooks Deployment: config is nil")
	}
	if strings.TrimSpace(image) == "" {
		return nil, fmt.Errorf("render webhooks Deployment: image is required")
	}
	if strings.TrimSpace(nats.Secret) == "" {
		return nil, fmt.Errorf("render webhooks Deployment: NATS secret is required")
	}
	if strings.TrimSpace(config.TLS.Secret) == "" {
		return nil, fmt.Errorf("render webhooks Deployment: TLS secret is required")
	}
	for _, repo := range config.Repos {
		if strings.TrimSpace(repo.Secret) == "" {
			return nil, fmt.Errorf("render webhooks Deployment: repo secret is required")
		}
	}

	labels := podLabels()
	replicas := int32(1)
	runAsNonRoot := true
	fsGroup := int64(65532)
	allowPrivilegeEscalation := false
	readOnlyRootFilesystem := true
	secretMode := int32(0o400)
	volumes, mounts := gatewayVolumes(config, nats.Secret, &secretMode)

	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      DeploymentName,
			Namespace: namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runAsNonRoot,
						FSGroup:      &fsGroup,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Volumes: volumes,
					Containers: []corev1.Container{{
						Name:    ContainerName,
						Image:   image,
						Command: []string{"octoba", "gateway"},
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: &allowPrivilegeEscalation,
							ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{"ALL"},
							},
						},
						Ports: []corev1.ContainerPort{{
							Name:          "https",
							ContainerPort: ContainerPort,
							Protocol:      corev1.ProtocolTCP,
						}},
						Env: gatewayEnvironment(nats),
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{
								HTTPGet: &corev1.HTTPGetAction{
									Path: ReadyPath,
									Port: intstr.FromInt32(ReadyPort),
								},
							},
						},
						VolumeMounts: mounts,
					}},
				},
			},
		},
	}, nil
}

// RenderService renders the webhook gateway Service.
func RenderService(namespace string) *corev1.Service {
	labels := podLabels()
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ServiceName,
			Namespace: namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: labels,
			Ports: []corev1.ServicePort{{
				Name:       "https",
				Port:       ServicePort,
				TargetPort: intstr.FromInt32(ContainerPort),
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}
}

func gatewayVolumes(config *Config, natsSecret string, secretMode *int32) ([]corev1.Volume, []corev1.VolumeMount) {
	optionalRoutes := true
	volumes := []corev1.Volume{
		{
			Name: configVolumeName,
			VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{
					Sources: []corev1.VolumeProjection{
						{
							ConfigMap: &corev1.ConfigMapProjection{
								LocalObjectReference: corev1.LocalObjectReference{Name: ConfigMapName},
							},
						},
						{
							ConfigMap: &corev1.ConfigMapProjection{
								LocalObjectReference: corev1.LocalObjectReference{Name: RoutesConfigMapName},
								Optional:             &optionalRoutes,
							},
						},
					},
				},
			},
		},
		{
			Name: natsVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: natsSecret, DefaultMode: secretMode},
			},
		},
		{
			Name: tlsVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: config.TLS.Secret, DefaultMode: secretMode},
			},
		},
	}
	mounts := []corev1.VolumeMount{
		{Name: configVolumeName, MountPath: ConfigMountPath, ReadOnly: true},
		{Name: natsVolumeName, MountPath: NATSSecretMountPath, ReadOnly: true},
		{Name: tlsVolumeName, MountPath: TLSSecretMountPath, ReadOnly: true},
	}

	for index, secret := range repoSecrets(config) {
		name := repoVolumePrefix + strconv.Itoa(index)
		volumes = append(volumes, corev1.Volume{
			Name: name,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: secret, DefaultMode: secretMode},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      name,
			MountPath: RepoSecretMountPath + "/" + secret,
			ReadOnly:  true,
		})
	}
	return volumes, mounts
}

func repoSecrets(config *Config) []string {
	seen := make(map[string]struct{}, len(config.Repos))
	for _, repo := range config.Repos {
		seen[repo.Secret] = struct{}{}
	}

	secrets := make([]string, 0, len(seen))
	for secret := range seen {
		secrets = append(secrets, secret)
	}
	sort.Strings(secrets)
	return secrets
}

func gatewayEnvironment(nats NATSConfig) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: bootstrap.EnvNATSURL, Value: nats.URL},
		{Name: bootstrap.EnvNATSAuth, Value: string(nats.Auth)},
		{Name: bootstrap.EnvNATSTLS, Value: strconv.FormatBool(nats.TLS)},
		{Name: bootstrap.EnvNATSStream, Value: nats.Stream},
		{Name: bootstrap.EnvNATSMaxPayload, Value: nats.Payload},
	}
}

func resourceLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "Octoba",
		"app.kubernetes.io/component":  Component,
	}
}

func podLabels() map[string]string {
	labels := resourceLabels()
	labels["app.kubernetes.io/name"] = Component
	return labels
}
