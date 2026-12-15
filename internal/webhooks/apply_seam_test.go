//go:build seam

package webhooks

import (
	"context"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestApplyService(t *testing.T) {
	policy := corev1.IPFamilyPolicyPreferDualStack
	tests := []struct {
		name                string
		existing            *corev1.Service
		wantResourceVersion string
		wantSpec            corev1.ServiceSpec
	}{
		{name: "creates a missing Service"},
		{
			name: "preserves live fields of an existing Service",
			existing: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:            ServiceName,
					Namespace:       "octoba",
					ResourceVersion: "1",
				},
				Spec: corev1.ServiceSpec{
					ClusterIP:           "10.96.0.10",
					ClusterIPs:          []string{"10.96.0.10"},
					IPFamilies:          []corev1.IPFamily{corev1.IPv4Protocol},
					IPFamilyPolicy:      &policy,
					HealthCheckNodePort: 30123,
				},
			},
			wantResourceVersion: "1",
			wantSpec: corev1.ServiceSpec{
				ClusterIP:           "10.96.0.10",
				ClusterIPs:          []string{"10.96.0.10"},
				IPFamilies:          []corev1.IPFamily{corev1.IPv4Protocol},
				IPFamilyPolicy:      &policy,
				HealthCheckNodePort: 30123,
			},
		},
		{
			name: "preserves a headless Service cluster IP",
			existing: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:            ServiceName,
					Namespace:       "octoba",
					ResourceVersion: "2",
				},
				Spec: corev1.ServiceSpec{ClusterIP: "None"},
			},
			wantResourceVersion: "2",
			wantSpec:            corev1.ServiceSpec{ClusterIP: "None"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			if tt.existing != nil {
				if _, err := client.CoreV1().Services(tt.existing.Namespace).Create(context.Background(), tt.existing, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed Service: %v", err)
				}
			}

			desired := RenderService("octoba")
			if err := ApplyService(context.Background(), client.CoreV1().Services("octoba"), desired); err != nil {
				t.Fatalf("ApplyService() error = %v", err)
			}
			if desired.ResourceVersion != "" {
				t.Errorf("desired ResourceVersion = %q, want empty", desired.ResourceVersion)
			}
			if desired.Spec.ClusterIP != "" {
				t.Errorf("desired ClusterIP = %q, want empty", desired.Spec.ClusterIP)
			}

			list, err := client.CoreV1().Services("octoba").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list Services: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("got %d Services, want 1", len(list.Items))
			}
			if got := list.Items[0].ResourceVersion; got != tt.wantResourceVersion {
				t.Errorf("ResourceVersion = %q, want %q", got, tt.wantResourceVersion)
			}
			wantSpec := desired.Spec
			wantSpec.ClusterIP = tt.wantSpec.ClusterIP
			wantSpec.ClusterIPs = tt.wantSpec.ClusterIPs
			wantSpec.IPFamilies = tt.wantSpec.IPFamilies
			wantSpec.IPFamilyPolicy = tt.wantSpec.IPFamilyPolicy
			wantSpec.HealthCheckNodePort = tt.wantSpec.HealthCheckNodePort
			if got := list.Items[0].Spec; !reflect.DeepEqual(got, wantSpec) {
				t.Errorf("Service spec = %+v, want %+v", got, wantSpec)
			}
		})
	}
}
