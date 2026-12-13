package apply

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// CronWorkflowAPIVersion is the Argo Workflows API version for CronWorkflows.
	CronWorkflowAPIVersion = WorkflowTemplateAPIVersion
	// CronWorkflowKind is the Argo CronWorkflow kind.
	CronWorkflowKind = "CronWorkflow"
	// ScheduleComponent marks a schedule's generated resources.
	ScheduleComponent = "schedule"
	// CronWorkflowTimezone is the timezone Octoba schedules use.
	CronWorkflowTimezone = "UTC"
	// CronWorkflowConcurrencyPolicy skips a run while the previous run is active.
	CronWorkflowConcurrencyPolicy = "Forbid"
)

// CronWorkflow is the subset of an Argo CronWorkflow Octoba renders.
type CronWorkflow struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CronWorkflowSpec `json:"spec,omitempty"`
}

// CronWorkflowSpec holds the cron expression and the workflow it starts.
type CronWorkflowSpec struct {
	Schedules         []string                 `json:"schedules,omitempty"`
	Timezone          string                   `json:"timezone,omitempty"`
	ConcurrencyPolicy string                   `json:"concurrencyPolicy,omitempty"`
	WorkflowSpec      CronWorkflowWorkflowSpec `json:"workflowSpec,omitempty"`
}

// CronWorkflowWorkflowSpec references the schedule's WorkflowTemplate.
type CronWorkflowWorkflowSpec struct {
	WorkflowTemplateRef *WorkflowTemplateRef `json:"workflowTemplateRef,omitempty"`
	Arguments           *Arguments           `json:"arguments,omitempty"`
}

// WorkflowTemplateRef references a WorkflowTemplate by name.
type WorkflowTemplateRef struct {
	Name string `json:"name,omitempty"`
}
