package bootstrap

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRenderServiceAccount(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
	}{
		{name: "default namespace", namespace: "octoba"},
		{name: "custom namespace", namespace: "flows"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serviceAccount := RenderServiceAccount(tt.namespace)

			if serviceAccount.Name != ServiceAccountName {
				t.Errorf("Name = %q, want %q", serviceAccount.Name, ServiceAccountName)
			}
			if serviceAccount.Namespace != tt.namespace {
				t.Errorf("Namespace = %q, want %q", serviceAccount.Namespace, tt.namespace)
			}
			assertSharedLabels(t, serviceAccount.Labels)
		})
	}
}

func TestRenderClusterRole(t *testing.T) {
	role := RenderClusterRole()

	if role.Name != ClusterRoleName {
		t.Errorf("Name = %q, want %q", role.Name, ClusterRoleName)
	}
	if role.Namespace != "" {
		t.Errorf("Namespace = %q, want empty for a cluster-scoped role", role.Namespace)
	}
	assertSharedLabels(t, role.Labels)

	if len(role.Rules) != 2 {
		t.Fatalf("got %d rules, want 2: %v", len(role.Rules), role.Rules)
	}

	configMaps := policyRule(t, role.Rules, "", "configmaps")
	assertVerbs(t, configMaps.Verbs, []string{"list", "watch", "create", "get", "update", "delete"})

	workflows := policyRule(t, role.Rules, "argoproj.io", "workflows")
	assertVerbs(t, workflows.Verbs, []string{"create", "get"})
}

func TestRenderWorkflowClusterRole(t *testing.T) {
	role := RenderWorkflowClusterRole()

	if role.Name != WorkflowClusterRoleName {
		t.Errorf("Name = %q, want %q", role.Name, WorkflowClusterRoleName)
	}
	if role.Namespace != "" {
		t.Errorf("Namespace = %q, want empty for a cluster-scoped role", role.Namespace)
	}
	assertSharedLabels(t, role.Labels)

	if len(role.Rules) != 1 {
		t.Fatalf("got %d rules, want 1: %v", len(role.Rules), role.Rules)
	}
	results := policyRule(t, role.Rules, "argoproj.io", "workflowtaskresults")
	assertVerbs(t, results.Verbs, []string{"create", "patch"})
}

func TestRenderRoleBinding(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
	}{
		{name: "default namespace", namespace: "octoba"},
		{name: "custom namespace", namespace: "flows"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binding := RenderRoleBinding(tt.namespace)

			if binding.Name != RoleBindingName {
				t.Errorf("Name = %q, want %q", binding.Name, RoleBindingName)
			}
			if binding.Namespace != tt.namespace {
				t.Errorf("Namespace = %q, want %q", binding.Namespace, tt.namespace)
			}
			assertSharedLabels(t, binding.Labels)

			wantRef := rbacv1.RoleRef{
				APIGroup: rbacv1.GroupName,
				Kind:     "ClusterRole",
				Name:     ClusterRoleName,
			}
			if binding.RoleRef != wantRef {
				t.Errorf("RoleRef = %+v, want %+v", binding.RoleRef, wantRef)
			}

			if len(binding.Subjects) != 1 {
				t.Fatalf("got %d subjects, want 1: %v", len(binding.Subjects), binding.Subjects)
			}
			wantSubject := rbacv1.Subject{
				Kind:      rbacv1.ServiceAccountKind,
				Name:      ServiceAccountName,
				Namespace: tt.namespace,
			}
			if binding.Subjects[0] != wantSubject {
				t.Errorf("Subjects[0] = %+v, want %+v", binding.Subjects[0], wantSubject)
			}
		})
	}
}

func TestApplyServiceAccount(t *testing.T) {
	tests := []struct {
		name     string
		existing *corev1.ServiceAccount
	}{
		{name: "creates a missing ServiceAccount"},
		{
			name: "replaces an existing ServiceAccount",
			existing: &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
				Name:            ServiceAccountName,
				Namespace:       "octoba",
				ResourceVersion: "1",
				Labels:          map[string]string{"app.kubernetes.io/component": "old"},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			if tt.existing != nil {
				if _, err := client.CoreV1().ServiceAccounts(tt.existing.Namespace).Create(context.Background(), tt.existing, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed ServiceAccount: %v", err)
				}
			}

			desired := RenderServiceAccount("octoba")
			if err := ApplyServiceAccount(context.Background(), client.CoreV1().ServiceAccounts("octoba"), desired); err != nil {
				t.Fatalf("ApplyServiceAccount() error = %v", err)
			}
			if desired.ResourceVersion != "" {
				t.Errorf("desired ResourceVersion = %q, want empty", desired.ResourceVersion)
			}

			list, err := client.CoreV1().ServiceAccounts("octoba").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list ServiceAccounts: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("got %d ServiceAccounts, want 1", len(list.Items))
			}
			if got := list.Items[0].Labels["app.kubernetes.io/component"]; got != "common" {
				t.Errorf("component label = %q, want %q", got, "common")
			}
		})
	}
}

func TestApplyClusterRole(t *testing.T) {
	tests := []struct {
		name     string
		existing *rbacv1.ClusterRole
	}{
		{name: "creates a missing ClusterRole"},
		{
			name: "replaces an existing ClusterRole",
			existing: &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{
				Name:            ClusterRoleName,
				ResourceVersion: "1",
				Labels:          map[string]string{"app.kubernetes.io/component": "old"},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			if tt.existing != nil {
				if _, err := client.RbacV1().ClusterRoles().Create(context.Background(), tt.existing, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed ClusterRole: %v", err)
				}
			}

			desired := RenderClusterRole()
			if err := ApplyClusterRole(context.Background(), client.RbacV1().ClusterRoles(), desired); err != nil {
				t.Fatalf("ApplyClusterRole() error = %v", err)
			}
			if desired.ResourceVersion != "" {
				t.Errorf("desired ResourceVersion = %q, want empty", desired.ResourceVersion)
			}

			list, err := client.RbacV1().ClusterRoles().List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list ClusterRoles: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("got %d ClusterRoles, want 1", len(list.Items))
			}
			if got := list.Items[0].Labels["app.kubernetes.io/component"]; got != "common" {
				t.Errorf("component label = %q, want %q", got, "common")
			}
		})
	}
}

func TestApplyRoleBinding(t *testing.T) {
	tests := []struct {
		name     string
		existing *rbacv1.RoleBinding
	}{
		{name: "creates a missing RoleBinding"},
		{
			name: "replaces an existing RoleBinding",
			existing: &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
				Name:            RoleBindingName,
				Namespace:       "octoba",
				ResourceVersion: "1",
				Labels:          map[string]string{"app.kubernetes.io/component": "old"},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			if tt.existing != nil {
				if _, err := client.RbacV1().RoleBindings(tt.existing.Namespace).Create(context.Background(), tt.existing, metav1.CreateOptions{}); err != nil {
					t.Fatalf("seed RoleBinding: %v", err)
				}
			}

			desired := RenderRoleBinding("octoba")
			if err := ApplyRoleBinding(context.Background(), client.RbacV1().RoleBindings("octoba"), desired); err != nil {
				t.Fatalf("ApplyRoleBinding() error = %v", err)
			}
			if desired.ResourceVersion != "" {
				t.Errorf("desired ResourceVersion = %q, want empty", desired.ResourceVersion)
			}

			list, err := client.RbacV1().RoleBindings("octoba").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list RoleBindings: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("got %d RoleBindings, want 1", len(list.Items))
			}
			if got := list.Items[0].Labels["app.kubernetes.io/component"]; got != "common" {
				t.Errorf("component label = %q, want %q", got, "common")
			}
		})
	}
}

func policyRule(t *testing.T, rules []rbacv1.PolicyRule, apiGroup, resource string) rbacv1.PolicyRule {
	t.Helper()

	for _, rule := range rules {
		if contains(rule.APIGroups, apiGroup) && contains(rule.Resources, resource) {
			return rule
		}
	}
	t.Fatalf("no rule for %q %q in %v", apiGroup, resource, rules)
	return rbacv1.PolicyRule{}
}

func assertVerbs(t *testing.T, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("verbs = %v, want %v", got, want)
	}
	for _, verb := range want {
		if !contains(got, verb) {
			t.Errorf("verbs = %v, missing %q", got, verb)
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
