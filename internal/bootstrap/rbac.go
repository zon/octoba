package bootstrap

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	typedrbacv1 "k8s.io/client-go/kubernetes/typed/rbac/v1"
)

const (
	// ServiceAccountName is the name of the dispatcher ServiceAccount.
	ServiceAccountName = "dispatcher"
	// ClusterRoleName is the name of the dispatcher ClusterRole.
	ClusterRoleName = "dispatcher"
	// WorkflowClusterRoleName is the name of the workflow ClusterRole.
	WorkflowClusterRoleName = "workflow"
	// RoleBindingName is the name of the dispatcher RoleBinding.
	RoleBindingName = "dispatcher"
)

// RenderServiceAccount builds the dispatcher ServiceAccount.
func RenderServiceAccount(namespace string) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ServiceAccountName,
			Namespace: namespace,
			Labels:    sharedLabels(),
		},
	}
}

// RenderClusterRole builds the dispatcher ClusterRole.
func RenderClusterRole() *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{
			Name:   ClusterRoleName,
			Labels: sharedLabels(),
		},
		Rules: dispatcherPolicyRules(),
	}
}

// RenderWorkflowClusterRole builds the ClusterRole that lets Argo's executor
// record workflow task results.
func RenderWorkflowClusterRole() *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{
			Name:   WorkflowClusterRoleName,
			Labels: sharedLabels(),
		},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{"argoproj.io"},
			Resources: []string{"workflowtaskresults"},
			Verbs:     []string{"create", "patch"},
		}},
	}
}

// RenderRoleBinding builds the RoleBinding that grants the ClusterRole to the dispatcher ServiceAccount.
func RenderRoleBinding(namespace string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      RoleBindingName,
			Namespace: namespace,
			Labels:    sharedLabels(),
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "ClusterRole",
			Name:     ClusterRoleName,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      ServiceAccountName,
			Namespace: namespace,
		}},
	}
}

// ApplyServiceAccount creates or replaces a ServiceAccount.
func ApplyServiceAccount(ctx context.Context, serviceAccounts typedcorev1.ServiceAccountInterface, desired *corev1.ServiceAccount) error {
	existing, err := serviceAccounts.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get ServiceAccount %q: %w", desired.Name, err)
		}
		if _, err := serviceAccounts.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create ServiceAccount %q: %w", desired.Name, err)
		}
		return nil
	}

	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	if _, err := serviceAccounts.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update ServiceAccount %q: %w", desired.Name, err)
	}
	return nil
}

// ApplyClusterRole creates or replaces a ClusterRole.
func ApplyClusterRole(ctx context.Context, clusterRoles typedrbacv1.ClusterRoleInterface, desired *rbacv1.ClusterRole) error {
	existing, err := clusterRoles.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get ClusterRole %q: %w", desired.Name, err)
		}
		if _, err := clusterRoles.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create ClusterRole %q: %w", desired.Name, err)
		}
		return nil
	}

	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	if _, err := clusterRoles.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update ClusterRole %q: %w", desired.Name, err)
	}
	return nil
}

// ApplyRoleBinding creates or replaces a RoleBinding.
func ApplyRoleBinding(ctx context.Context, roleBindings typedrbacv1.RoleBindingInterface, desired *rbacv1.RoleBinding) error {
	existing, err := roleBindings.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get RoleBinding %q: %w", desired.Name, err)
		}
		if _, err := roleBindings.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create RoleBinding %q: %w", desired.Name, err)
		}
		return nil
	}

	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	if _, err := roleBindings.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update RoleBinding %q: %w", desired.Name, err)
	}
	return nil
}

func dispatcherPolicyRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		{
			APIGroups: []string{""},
			Resources: []string{"configmaps"},
			Verbs:     []string{"list", "watch", "create", "get", "update", "delete"},
		},
		{
			APIGroups: []string{"argoproj.io"},
			Resources: []string{"workflows"},
			Verbs:     []string{"create", "get"},
		},
	}
}
