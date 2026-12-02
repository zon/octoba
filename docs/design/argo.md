# Argo Workflows Design

How Octoba dispatches messages and runs Argo Workflows.

## Dispatcher

`octoba bootstrap` creates one cluster-wide dispatcher Deployment in the Octoba namespace. `octoba apply` creates one dispatcher ConfigMap per `.octoba/*.yaml` config. The ConfigMap lists the stream subject patterns, WorkflowTemplate names, target namespaces, and dead-letter settings. Its name includes the [normalized repository identifier](commands.md) and the config name. It carries `app.kubernetes.io/component: dispatcher`.

The dispatcher watches the dispatcher ConfigMaps. It consumes each unique subject pattern from the application NATS stream with a durable consumer. For each WorkflowTemplate with a subject pattern that matches the message subject, it creates a Workflow from that template. It does not copy the message or resolve input mapping for the Workflow. It acknowledges the source message only after every matching Workflow is created or a dead letter is published for it. It derives the Workflow name from the configured workflow name, stream name, and sequence, so a redelivery does not create a second Workflow. See [Work](work.md) for the step inputs.

When a Workflow create fails, the dispatcher retries the message. It gives up after the largest dead-letter `attempts` among the matching workflows. It then publishes a dead letter for each workflow that still has no Workflow. It acknowledges the message when every matching workflow is created or has a dead letter. A workflow without a dead letter keeps the message unacknowledged until its create succeeds. See [Dead Letter](dead-letter.md).

`octoba bootstrap` creates the dispatcher ServiceAccount in the Octoba namespace and the ClusterRole. The ServiceAccount can list and watch dispatcher ConfigMaps in the Octoba namespace. A RoleBinding in each workflow namespace binds the ServiceAccount and lets the dispatcher create and read Workflows there. Its name uses the [normalized repository identifier](commands.md) and the config name.

## Workflows

`octoba apply` creates one WorkflowTemplate per workflow in the namespace from the repository config. Its name is the workflow name, which defaults to the normalized `<file-name>-<subject-pattern>`. It also creates one work ConfigMap per workflow. Its name is `<workflow-name>-work`. It carries `app.kubernetes.io/component: work`. The template mounts the work ConfigMap and the copied NATS Secret. The template sets its retry limit from the dead-letter `attempts` when the workflow has a dead letter.

## Work

The WorkflowTemplate runs [`octoba work`](./commands.md#octoba-work). See [Work](work.md) for the step details and [Dead Letter](dead-letter.md) for failure handling.

The template does not declare Argo output parameters.
