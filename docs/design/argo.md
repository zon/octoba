# Argo Workflows Design

How Octoba dispatches messages and runs Argo Workflows.

## Dispatcher

`octoba bootstrap` creates one cluster-wide dispatcher Deployment in the Octoba namespace. `octoba apply` creates one dispatcher ConfigMap per `.octoba/*.yaml` repository config file.

The ConfigMap lists the workflow subject patterns with their activation sequences, WorkflowTemplate names, target namespace, dead-letter settings, and the stream creation time. Its name includes the [repository identifier](commands.md#octoba-apply) and the config name. It carries `app.kubernetes.io/component: dispatcher`.

The ConfigMap must fit the Kubernetes 1 MiB limit. [`octoba apply`](commands.md#octoba-apply) errors when it would not.

The dispatcher watches the dispatcher ConfigMaps and creates their consumers. It replaces a consumer when its ConfigMap changes. See [Consumers](consumers.md).

For each workflow in the ConfigMap with a subject pattern that matches the message subject, it creates a Workflow from the workflow's WorkflowTemplate. It does not copy the message or resolve input mapping for the Workflow. It acknowledges the source message only after it resolves each matching workflow.

It derives the Workflow name from the configured workflow name, the stream name, the stream epoch, and the sequence. It truncates the configured name and appends a short hash of those values, so the Workflow name is at most 63 characters. A message delivered again does not create a second Workflow. See [Work](work.md) for the step inputs and [Dead Letter](dead-letter.md#dispatch) for retry and give-up behavior.

`octoba bootstrap` creates the dispatcher ServiceAccount in the Octoba namespace and the ClusterRole. The ServiceAccount can list and watch dispatcher ConfigMaps in the Octoba namespace. It can create, read, update, and delete dispatcher state ConfigMaps. See [Consumers](consumers.md#permissions). A RoleBinding in each workflow namespace binds the ServiceAccount and lets the dispatcher create and read Workflows there. Its name uses the [repository identifier](commands.md#octoba-apply) and the config name.

## Workflows

`octoba apply` creates one WorkflowTemplate per workflow in the namespace from the repository config. Its name is the workflow name. See [Config](config.md#workflows) for the default and length rules. It also creates one work ConfigMap per workflow. Its name is `<workflow-name>-work`. It carries `app.kubernetes.io/component: work`.

The template mounts the work ConfigMap and the copied NATS Secret. The template sets its retry limit from the dead-letter work `attempts` when the workflow has a dead letter. It sets `retryPolicy: OnFailure` and the expression `asInt(lastRetry.exitCode) != 3`. See [Dead Letter](dead-letter.md#work) for the exit codes.

It sets `ttlStrategy.secondsAfterCompletion` from the workflow `ttl` or `limits.workflowTTL`. Deleting the Workflow removes its pods.

Argo may delete a Workflow before its source message leaves the stream. A replay then creates a new Workflow and reruns the step. See [Work](work.md#output) for output dedupe.

## Work

The WorkflowTemplate runs [`octoba work`](commands.md#octoba-work). See [Work](work.md) for the step details and [Dead Letter](dead-letter.md) for failure handling.

The template does not declare Argo output parameters.
