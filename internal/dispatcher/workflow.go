package dispatcher

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const (
	// WorkflowAPIVersion is the Argo Workflows API version.
	WorkflowAPIVersion = "argoproj.io/v1alpha1"
	// WorkflowKind is the Argo Workflows Workflow kind.
	WorkflowKind = "Workflow"
)

// WorkflowResource is the Kubernetes resource for an Argo Workflow.
var WorkflowResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "workflows",
}

// WorkflowClient creates Argo Workflows through a dynamic Kubernetes client.
type WorkflowClient struct {
	Dynamic dynamic.Interface
}

// NewWorkflowClient returns a Workflow creator for a dynamic client.
func NewWorkflowClient(client dynamic.Interface) *WorkflowClient {
	return &WorkflowClient{Dynamic: client}
}

// CreateWorkflow creates a Workflow from its template. An existing Workflow is
// already resolved, so it does not fail the dispatch.
func (c *WorkflowClient) CreateWorkflow(ctx context.Context, workflow Workflow) error {
	if c == nil || c.Dynamic == nil {
		return fmt.Errorf("create Workflow %q: dynamic client is nil", workflow.Name)
	}

	_, err := c.Dynamic.Resource(WorkflowResource).
		Namespace(workflow.Namespace).
		Create(ctx, RenderWorkflow(workflow), metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create Workflow %q in namespace %q: %w", workflow.Name, workflow.Namespace, err)
	}
	return nil
}

// RenderWorkflow renders the Workflow object for one workflow request.
func RenderWorkflow(workflow Workflow) *unstructured.Unstructured {
	parameters := make([]any, 0, len(workflowParameterNames))
	for _, name := range workflowParameterNames {
		value, ok := workflow.Parameters[name]
		if !ok {
			continue
		}
		parameters = append(parameters, map[string]any{
			"name":  name,
			"value": value,
		})
	}

	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": WorkflowAPIVersion,
		"kind":       WorkflowKind,
		"metadata": map[string]any{
			"name":      workflow.Name,
			"namespace": workflow.Namespace,
		},
		"spec": map[string]any{
			"workflowTemplateRef": map[string]any{"name": workflow.Template},
			"arguments": map[string]any{
				"parameters": parameters,
			},
		},
	}}
}
