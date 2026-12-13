//go:build e2e

package e2e

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestArgoManifestURL(t *testing.T) {
	if !regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(argoVersion) {
		t.Errorf("Argo version = %q, want a pinned release version", argoVersion)
	}

	url := argoManifestURL(argoVersion)
	if !strings.HasPrefix(url, "https://github.com/argoproj/argo-workflows/releases/download/") {
		t.Errorf("Argo manifest URL = %q, want the pinned release download", url)
	}
	if !strings.Contains(url, "/"+argoVersion+"/") {
		t.Errorf("Argo manifest URL = %q, want version %q", url, argoVersion)
	}
	if !strings.HasSuffix(url, "/install.yaml") {
		t.Errorf("Argo manifest URL = %q, want install.yaml", url)
	}
}

func TestArgoInstallArgs(t *testing.T) {
	args := argoInstallArgs(cluster{context: "kind-octoba-e2e"})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--context kind-octoba-e2e",
		"--namespace " + argoNamespace,
		"--filename " + argoManifestURL(argoVersion),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("Argo install args %q do not contain %q", joined, want)
		}
	}

	joined = strings.Join(argoInstallArgs(cluster{}), " ")
	if strings.Contains(joined, "--context") {
		t.Errorf("Argo install args %q contain a context, want none", joined)
	}
}

func TestCRDEstablished(t *testing.T) {
	tests := []struct {
		name       string
		conditions []interface{}
		want       bool
	}{
		{
			name: "established",
			conditions: []interface{}{
				map[string]interface{}{"type": "NamesAccepted", "status": "True"},
				map[string]interface{}{"type": "Established", "status": "True"},
			},
			want: true,
		},
		{
			name: "not established",
			conditions: []interface{}{
				map[string]interface{}{"type": "Established", "status": "False"},
			},
			want: false,
		},
		{
			name: "missing conditions",
			want: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			crd := &unstructured.Unstructured{Object: map[string]interface{}{
				"status": map[string]interface{}{"conditions": test.conditions},
			}}
			if got := crdEstablished(crd); got != test.want {
				t.Errorf("crdEstablished = %t, want %t", got, test.want)
			}
		})
	}
}

func TestWaitForWorkflowTemplateCRD(t *testing.T) {
	crd := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata": map[string]interface{}{
			"name": "workflowtemplates.argoproj.io",
		},
		"status": map[string]interface{}{
			"conditions": []interface{}{
				map[string]interface{}{"type": "Established", "status": "True"},
			},
		},
	}}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			customResourceDefinitionResource: "CustomResourceDefinitionList",
		},
		crd,
	)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitForWorkflowTemplateCRD(ctx, client); err != nil {
		t.Fatalf("wait for WorkflowTemplate CRD: %v", err)
	}
}

func TestWaitForCronWorkflowCRD(t *testing.T) {
	crd := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata": map[string]interface{}{
			"name": cronWorkflowCRDName,
		},
		"status": map[string]interface{}{
			"conditions": []interface{}{
				map[string]interface{}{"type": "Established", "status": "True"},
			},
		},
	}}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			customResourceDefinitionResource: "CustomResourceDefinitionList",
		},
		crd,
	)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitForCronWorkflowCRD(ctx, client); err != nil {
		t.Fatalf("wait for CronWorkflow CRD: %v", err)
	}
}

func TestWaitForArgoController(t *testing.T) {
	client := fake.NewSimpleClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:       argoControllerDeployment,
			Namespace:  argoNamespace,
			Generation: 1,
		},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: 1,
			AvailableReplicas:  1,
			Conditions: []appsv1.DeploymentCondition{{
				Type:   appsv1.DeploymentAvailable,
				Status: corev1.ConditionTrue,
			}},
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitForArgoController(ctx, client); err != nil {
		t.Fatalf("wait for Argo controller: %v", err)
	}
}

func TestDeploymentReady(t *testing.T) {
	available := appsv1.DeploymentCondition{
		Type:   appsv1.DeploymentAvailable,
		Status: corev1.ConditionTrue,
	}

	tests := []struct {
		name       string
		deployment *appsv1.Deployment
		want       bool
	}{
		{
			name: "available",
			deployment: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Status: appsv1.DeploymentStatus{
					ObservedGeneration: 2,
					AvailableReplicas:  1,
					Conditions:         []appsv1.DeploymentCondition{available},
				},
			},
			want: true,
		},
		{
			name: "stale generation",
			deployment: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Generation: 3},
				Status: appsv1.DeploymentStatus{
					ObservedGeneration: 2,
					AvailableReplicas:  1,
					Conditions:         []appsv1.DeploymentCondition{available},
				},
			},
			want: false,
		},
		{
			name: "no available replicas",
			deployment: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Status: appsv1.DeploymentStatus{
					ObservedGeneration: 2,
					Conditions:         []appsv1.DeploymentCondition{available},
				},
			},
			want: false,
		},
		{
			name: "not available",
			deployment: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Status: appsv1.DeploymentStatus{
					ObservedGeneration: 2,
					AvailableReplicas:  1,
					Conditions: []appsv1.DeploymentCondition{{
						Type:   appsv1.DeploymentAvailable,
						Status: corev1.ConditionFalse,
					}},
				},
			},
			want: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := deploymentReady(test.deployment); got != test.want {
				t.Errorf("deploymentReady = %t, want %t", got, test.want)
			}
		})
	}
}
