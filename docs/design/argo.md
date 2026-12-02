# Argo Workflows Design

How Octoba dispatches messages and runs Argo Workflows.

## Dispatcher

`octoba bootstrap` creates one cluster-wide dispatcher Deployment in the Octoba namespace. `octoba apply` creates one dispatcher ConfigMap per `.octoba/*.yaml` config. The ConfigMap lists the stream subjects, WorkflowTemplate names, target namespaces, and input mapping. Its name includes the [normalized repository identifier](commands.md) and the config name, and it carries `app.kubernetes.io/component: dispatcher`.

The dispatcher watches the dispatcher ConfigMaps. It consumes each unique subject from the application NATS stream with a durable consumer. For each matching workflow, it resolves the input mapping against the message and creates a Workflow from the WorkflowTemplate. It acknowledges the source message only after the Workflow create succeeds. It uses a deterministic Workflow name from the source message ID, so a redelivery does not create a second Workflow.

`octoba bootstrap` creates the dispatcher ServiceAccount in the Octoba namespace and the ClusterRole. The ServiceAccount can list and watch dispatcher ConfigMaps in the Octoba namespace. A RoleBinding in each workflow namespace binds the ServiceAccount and lets the dispatcher create and read Workflows there. Its name uses the [normalized repository identifier](commands.md) and the config name.

## Workflows

`octoba apply` creates one WorkflowTemplate per workflow in the namespace from the repository config. Its name is the workflow name, which defaults to the normalized `<file-name>-<subject>`. The dispatcher creates a Workflow in that namespace that references the WorkflowTemplate.

The dispatcher applies input mapping directly. It resolves `{{subject}}`, `{{header.*}}`, and `{{body.*}}` when building the Workflow arguments. It does not generate event names or copy the message to another bus.

## Output

`octoba apply` creates WorkflowTemplates with two steps:

* A work step that runs the configured command
* A [relay](./commands.md#octoba-relay-subjectmessage) step that publishes its input to the application NATS stream

The work step writes each output to its file path under `/outputs`. `/outputs` is an emptyDir in the work step pod. The template declares an Argo output parameter for each output, reading the file with `valueFrom.path`. A `default` becomes the parameter's `valueFrom.default`. The relay step receives those values as input parameters. The Argo controller carries the content between the step pods, so the steps do not share a volume.

The work step can call [`octoba validate`](./commands.md#octoba-validate-subjectmessage) before writing output to check it fits. The relay step publishes the content it receives. The Argo integration enforces required parameters and defaults. `octoba relay` publishes only the content it receives.
