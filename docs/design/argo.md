# Argo Workflows Design

How Octoba renders Workflows and runs them.

## Controller

The [Helm chart](helm.md) creates one cluster-wide [controller](controller.md) Deployment in the Octoba namespace. [`octoba apply`](commands.md#octoba-apply) creates one [`OctobaConfig`](octoba-config.md) per repository in its workflow namespace.

The controller watches the `OctobaConfig` and renders the resources it describes. It creates the WorkflowTemplates and work ConfigMaps in the config's namespace. It creates one consumer for the config and dispatches messages. See [Consumers](consumers.md).

The controller creates a Workflow from a workflow's WorkflowTemplate for each matching workflow. It does not copy the message or resolve input mapping for the Workflow. See [Consumers](consumers.md#dispatch) for dispatch and acknowledgment.

It derives the Workflow name from the configured workflow name, the stream name, the stream epoch, and the sequence. It truncates the configured name and appends a short hash of those values, so the Workflow name is at most 63 characters. A message delivered again does not create a second Workflow. See [Work](work.md) for the step inputs and [Dead Letter](dead-letter.md#dispatch) for retry and give-up behavior.

The chart creates the controller ServiceAccount in the Octoba namespace and the ClusterRole. The ServiceAccount can watch `OctobaConfig` resources, update their status, and read the cluster and webhook ConfigMaps. It can create, read, update, and delete WorkflowTemplates, work ConfigMaps, and owned Secrets in repository namespaces. See [Controller](controller.md#permissions).

The chart also creates the `workflow` ClusterRole. It lets Argo's executor create and patch `workflowtaskresults`. A RoleBinding in each namespace from `repoNamespaces` binds it to the namespace's `default` ServiceAccount. See [Argo Workflows RBAC](https://argo-workflows.readthedocs.io/en/latest/workflow-rbac/).

## Workflows

The controller creates one WorkflowTemplate per workflow in the `OctobaConfig` namespace. Its name is the workflow name. See [Config](config.md#workflows) for the default and length rules. It also creates one work ConfigMap per workflow. Its name is `<workflow-name>-work`. It carries `app.kubernetes.io/component: work`.

The template mounts the resources in [Work](work.md#step). The controller gives each Secret volume a unique name derived from the Secret name.

The template sets its retry limit from the dead-letter work `attempts` when the workflow has a dead letter. It sets `retryPolicy: OnFailure` and the expression `asInt(lastRetry.exitCode) != 3`. See [Dead Letter](dead-letter.md#work) for the exit codes.

It sets `ttlStrategy.secondsAfterCompletion` from the workflow `ttl` or `limits.workflowTTL`. Deleting the Workflow removes its pods.

When the workflow sets `mutex`, the template sets `synchronization.mutexes` to that name. Argo runs one Workflow with the same mutex and namespace at a time. See [Argo Synchronization](https://argo-workflows.readthedocs.io/en/latest/synchronization/).

Argo may delete a Workflow before its source message leaves the stream. A replay then creates a new Workflow and reruns the step. See [Work](work.md#output) for output dedupe.

## Work

The WorkflowTemplate runs [`octoba work`](commands.md#octoba-work). See [Work](work.md) for the step details and [Dead Letter](dead-letter.md) for failure handling.

The template does not declare Argo output parameters.
