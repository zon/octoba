package bootstrap

import (
	"context"
	"strconv"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRenderDeployment(t *testing.T) {
	payload := resource.MustParse("1Mi")

	tests := []struct {
		name       string
		namespace  string
		connection Connection
		stream     string
		limits     Limits
		image      []string
		wantImage  string
	}{
		{
			name:      "basic connection",
			namespace: "octoba",
			connection: Connection{
				URL:    "nats://nats.octoba.svc:4222",
				Secret: "nats",
				Auth:   AuthBasic,
			},
			stream: "octoba",
			limits: Limits{
				NATSPayload:      &payload,
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
			},
			image:     []string{"ghcr.io/zon/octoba", "1.0.0"},
			wantImage: "ghcr.io/zon/octoba:1.0.0",
		},
		{
			name:      "token with TLS in another namespace",
			namespace: "flows",
			connection: Connection{
				URL:    "nats://nats.flows.svc:4222",
				Secret: "credentials",
				Auth:   AuthToken,
				TLS:    true,
			},
			stream: "orders",
			limits: Limits{
				NATSPayload:      &payload,
				DispatchAttempts: 3,
				DispatchTimeout:  30 * time.Minute,
				WorkflowTTL:      24 * time.Hour,
			},
			image:     []string{"localhost:5000/octoba", "2.0.0"},
			wantImage: "localhost:5000/octoba:2.0.0",
		},
		{
			name:      "prebuilt image",
			namespace: "octoba",
			connection: Connection{
				URL:    "nats://nats.octoba.svc:4222",
				Secret: "nats",
				Auth:   AuthToken,
			},
			stream: "octoba",
			limits: Limits{
				NATSPayload:      &payload,
				DispatchAttempts: 5,
				DispatchTimeout:  time.Hour,
				WorkflowTTL:      168 * time.Hour,
			},
			image:     []string{"ghcr.io/zon/octoba:3.0.0"},
			wantImage: "ghcr.io/zon/octoba:3.0.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deployment, err := RenderDeployment(tt.namespace, tt.connection, tt.stream, tt.limits, tt.image...)
			if err != nil {
				t.Fatalf("RenderDeployment() error = %v", err)
			}

			if deployment.Name != DeploymentName {
				t.Errorf("Name = %q, want %q", deployment.Name, DeploymentName)
			}
			if deployment.Namespace != tt.namespace {
				t.Errorf("Namespace = %q, want %q", deployment.Namespace, tt.namespace)
			}
			assertSharedLabels(t, deployment.Labels)
			if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
				t.Errorf("Replicas = %v, want 1", deployment.Spec.Replicas)
			}
			if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
				t.Errorf("Strategy.Type = %q, want %q", deployment.Spec.Strategy.Type, appsv1.RecreateDeploymentStrategyType)
			}
			if deployment.Spec.Selector == nil {
				t.Fatal("Selector = nil, want a selector")
			}
			assertSharedLabels(t, deployment.Spec.Selector.MatchLabels)
			assertSharedLabels(t, deployment.Spec.Template.Labels)
			assertDeploymentNameLabel(t, deployment.Spec.Selector.MatchLabels)
			assertDeploymentNameLabel(t, deployment.Spec.Template.Labels)
			assertDeploymentLabelMapsSeparate(t, deployment)
			if got := deployment.Spec.Template.Spec.ServiceAccountName; got != ServiceAccountName {
				t.Errorf("ServiceAccountName = %q, want %q", got, ServiceAccountName)
			}

			if len(deployment.Spec.Template.Spec.Containers) != 1 {
				t.Fatalf("got %d containers, want 1", len(deployment.Spec.Template.Spec.Containers))
			}
			container := deployment.Spec.Template.Spec.Containers[0]
			if container.Name != ContainerName {
				t.Errorf("container name = %q, want %q", container.Name, ContainerName)
			}
			if container.Image != tt.wantImage {
				t.Errorf("container image = %q, want %q", container.Image, tt.wantImage)
			}
			if len(container.Command) != 2 || container.Command[0] != "octoba" || container.Command[1] != "dispatcher" {
				t.Errorf("container command = %v, want [octoba dispatcher]", container.Command)
			}
			assertNATSSecretMount(t, deployment, tt.connection.Secret)

			wantEnv := map[string]string{
				EnvNATSURL:          tt.connection.URL,
				EnvNATSSecret:       tt.connection.Secret,
				EnvNATSAuth:         string(tt.connection.Auth),
				EnvNATSTLS:          boolString(tt.connection.TLS),
				EnvNATSStream:       tt.stream,
				EnvNATSMaxPayload:   tt.limits.NATSPayload.String(),
				EnvDispatchAttempts: strconv.Itoa(tt.limits.DispatchAttempts),
				EnvDispatchTimeout:  formatDuration(tt.limits.DispatchTimeout),
				EnvWorkflowTTL:      formatDuration(tt.limits.WorkflowTTL),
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
		})
	}
}

func TestRenderDeploymentRejectsMissingImage(t *testing.T) {
	tests := []struct {
		name  string
		image []string
	}{
		{name: "no image"},
		{name: "missing repository", image: []string{"", "1.0.0"}},
		{name: "missing tag", image: []string{"ghcr.io/zon/octoba", ""}},
		{name: "empty image", image: []string{""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := RenderDeployment("octoba", Connection{}, "octoba", Limits{}, tt.image...); err == nil {
				t.Fatal("RenderDeployment() error = nil, want an error")
			}
		})
	}
}

func TestApplyDeployment(t *testing.T) {
	payload := resource.MustParse("1Mi")
	connection := Connection{
		URL:    "nats://nats.octoba.svc:4222",
		Secret: "nats",
		Auth:   AuthBasic,
	}
	limits := Limits{
		NATSPayload:      &payload,
		DispatchAttempts: 5,
		DispatchTimeout:  time.Hour,
		WorkflowTTL:      168 * time.Hour,
	}

	tests := []struct {
		name     string
		existing []*appsv1.Deployment
	}{
		{
			name: "creates a missing Deployment",
		},
		{
			name: "replaces an existing Deployment",
			existing: []*appsv1.Deployment{{
				ObjectMeta: metav1.ObjectMeta{
					Name:      DeploymentName,
					Namespace: "octoba",
					Labels: map[string]string{
						"app.kubernetes.io/component": "old",
						"example.com/keep":            "yes",
					},
					Annotations: map[string]string{
						"deployment.kubernetes.io/revision":                "2",
						"kubectl.kubernetes.io/last-applied-configuration": "{}",
					},
					Finalizers: []string{"example.com/finalizer"},
					OwnerReferences: []metav1.OwnerReference{{
						APIVersion: "example.com/v1",
						Kind:       "Owner",
						Name:       "owner",
						UID:        types.UID("owner-id"),
					}},
				},
				Spec: appsv1.DeploymentSpec{
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{
								Name:  ContainerName,
								Image: "old:image",
							}},
						},
					},
				},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			for _, deployment := range tt.existing {
				if _, err := client.AppsV1().Deployments(deployment.Namespace).Create(context.Background(), deployment, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed Deployment: %v", err)
				}
			}
			desired, err := RenderDeployment("octoba", connection, "octoba", limits, "ghcr.io/zon/octoba", "1.0.0")
			if err != nil {
				t.Fatalf("RenderDeployment() error = %v", err)
			}

			if err := ApplyDeployment(context.Background(), client.AppsV1().Deployments("octoba"), desired); err != nil {
				t.Fatalf("ApplyDeployment() error = %v", err)
			}
			if desired.ResourceVersion != "" {
				t.Errorf("desired ResourceVersion = %q, want empty", desired.ResourceVersion)
			}

			got, err := client.AppsV1().Deployments("octoba").Get(context.Background(), DeploymentName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get Deployment: %v", err)
			}
			if got.Labels["app.kubernetes.io/component"] != "common" {
				t.Errorf("component label = %q, want %q", got.Labels["app.kubernetes.io/component"], "common")
			}
			if len(tt.existing) > 0 {
				if got.Labels["example.com/keep"] != "yes" {
					t.Errorf("kept label = %q, want %q", got.Labels["example.com/keep"], "yes")
				}
				for _, annotation := range []string{
					"deployment.kubernetes.io/revision",
					"kubectl.kubernetes.io/last-applied-configuration",
				} {
					if _, ok := got.Annotations[annotation]; !ok {
						t.Errorf("Deployment lost annotation %q", annotation)
					}
				}
				if len(got.Finalizers) != 1 || got.Finalizers[0] != "example.com/finalizer" {
					t.Errorf("Finalizers = %v, want [example.com/finalizer]", got.Finalizers)
				}
				if len(got.OwnerReferences) != 1 || got.OwnerReferences[0].Name != "owner" {
					t.Errorf("OwnerReferences = %v, want owner reference", got.OwnerReferences)
				}
			}
			if got.Spec.Template.Spec.Containers[0].Image != "ghcr.io/zon/octoba:1.0.0" {
				t.Errorf("container image = %q, want %q", got.Spec.Template.Spec.Containers[0].Image, "ghcr.io/zon/octoba:1.0.0")
			}

			list, err := client.AppsV1().Deployments("octoba").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list Deployments: %v", err)
			}
			if len(list.Items) != 1 {
				t.Errorf("got %d Deployments, want 1", len(list.Items))
			}
		})
	}
}

func assertNATSSecretMount(t *testing.T, deployment *appsv1.Deployment, secretName string) {
	t.Helper()

	podSpec := deployment.Spec.Template.Spec
	var volume *corev1.Volume
	for index := range podSpec.Volumes {
		if podSpec.Volumes[index].Name == NATSSecretVolumeName {
			volume = &podSpec.Volumes[index]
			break
		}
	}
	if volume == nil {
		t.Fatalf("Deployment has no %q volume", NATSSecretVolumeName)
	}
	if volume.Secret == nil || volume.Secret.SecretName != secretName {
		t.Errorf("volume %s = %+v, want Secret %q", NATSSecretVolumeName, volume.VolumeSource, secretName)
	}

	if len(podSpec.Containers) == 0 {
		t.Fatal("Deployment has no containers")
	}
	container := podSpec.Containers[0]
	for _, mount := range container.VolumeMounts {
		if mount.Name != NATSSecretVolumeName {
			continue
		}
		if mount.MountPath != NATSSecretMountPath {
			t.Errorf("mount path = %q, want %q", mount.MountPath, NATSSecretMountPath)
		}
		if !mount.ReadOnly {
			t.Error("NATS Secret mount is not read-only")
		}
		return
	}
	t.Fatalf("container has no %q volume mount", NATSSecretVolumeName)
}

func assertDeploymentNameLabel(t *testing.T, labels map[string]string) {
	t.Helper()

	if got := labels["app.kubernetes.io/name"]; got != DeploymentName {
		t.Errorf("name label = %q, want %q", got, DeploymentName)
	}
}

func assertDeploymentLabelMapsSeparate(t *testing.T, deployment *appsv1.Deployment) {
	t.Helper()

	deployment.Labels["test.octoba.dev/metadata"] = "true"
	if _, ok := deployment.Spec.Selector.MatchLabels["test.octoba.dev/metadata"]; ok {
		t.Error("Deployment labels share a map with the selector")
	}
	if _, ok := deployment.Spec.Template.Labels["test.octoba.dev/metadata"]; ok {
		t.Error("Deployment labels share a map with the pod template")
	}

	deployment.Spec.Selector.MatchLabels["test.octoba.dev/selector"] = "true"
	if _, ok := deployment.Spec.Template.Labels["test.octoba.dev/selector"]; ok {
		t.Error("Deployment selector shares a map with the pod template")
	}
}

func assertSharedLabels(t *testing.T, labels map[string]string) {
	t.Helper()

	if got := labels["app.kubernetes.io/managed-by"]; got != "Octoba" {
		t.Errorf("managed-by label = %q, want %q", got, "Octoba")
	}
	if got := labels["app.kubernetes.io/component"]; got != "common" {
		t.Errorf("component label = %q, want %q", got, "common")
	}
	for _, label := range []string{"app.kubernetes.io/part-of", "app.kubernetes.io/instance"} {
		if _, ok := labels[label]; ok {
			t.Errorf("resource has %q label, want none", label)
		}
	}
}

func environment(env []corev1.EnvVar) map[string]string {
	values := make(map[string]string, len(env))
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	return values
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
