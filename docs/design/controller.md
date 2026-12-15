# Controller Design

One service reconciles repository configs and dispatches messages.

## Service

The chart deploys one `controller` Deployment in the Octoba namespace. It runs `octoba controller`. It uses one replica with the `Recreate` strategy. Two active replicas would race on consumers and stream updates.

The controller holds the shared NATS credential. It is the only component that updates the stream and manages consumers. See [Connection](cluster-config.md#connection).

## Watches

* `OctobaConfig` across every namespace
* `cluster` ConfigMap in the Octoba namespace
* NATS reconnect events. See [NATS Connection](nats-connection.md#reconnect)

The controller uses one cluster-scoped `OctobaConfig` watch and keeps only the configs in `repoNamespaces`. The watch survives a change to the list.

The controller reconciles on every watch event and on a periodic resync.

It does not watch CronWorkflows. It repairs a CronWorkflow that changes or disappears on the next reconcile or resync. See [Schedule](schedule.md).

## Namespaces

`repoNamespaces` in the [cluster config](cluster-config.md) selects the namespaces the controller manages. The controller reads the list from the `cluster` ConfigMap and replaces it on every change.

The controller reconciles a namespace added to the list from the watch cache without a restart. It stops dispatch for the configs in a namespace removed from the list and sets `Ready=False` with `NamespaceNotAllowed`. It never reconciles a config in a namespace that never appears in the list.

A change to `repoNamespaces` or `limits` in the `cluster` ConfigMap updates the controller without a restart. It rebuilds the reconcile loop and dispatch service from the new config, then reconciles every allowed config. An invalid `cluster` ConfigMap keeps the last good config and retries on the next event or resync.

## Reconcile

For each `OctobaConfig`:

1. Validate the spec, the `octoba-git` Secret, the mounted Secrets, and the OpenCode Secret.
2. Acquire the stream lease.
3. Read the stream. Reset activation sequences when the stream creation time differs from `status.epoch`.
4. Add missing subjects: trigger patterns, trigger outputs, trigger dead letters, schedule outputs, schedule dead letters, and webhook subjects.
5. Render the WorkflowTemplates, work ConfigMaps, and CronWorkflows for every trigger and schedule.
6. Update the `webhook-routes` ConfigMap with the routes for valid configs.
7. Create, update, or delete generated resources to match the spec. Stop and set `Ready=False` with `NameConflict` when a generated name belongs to another config. Apply WorkflowTemplates before CronWorkflows so Argo can validate each CronWorkflow when it first sees it. Delete CronWorkflows before WorkflowTemplates. Argo does not retry a CronWorkflow that references a missing WorkflowTemplate until its resync.
8. Write `status` with the epoch, activation sequences, registered subjects, consumer name, `resume`, `observedGeneration`, and conditions.
9. Create or replace the consumer. Start or stop dispatch.
10. Release the lease.

A failed step sets `Ready=False` with the reason and leaves the last good resources in place. The controller retries on the next event or resync.

`Ready=True` means the WorkflowTemplates, work ConfigMaps, and CronWorkflows exist.

## Stream

The controller adds missing subjects under the [stream lease](cluster-config.md#stream). It never removes a subject. The lease allows one stream update at a time across controllers and future commands.

A schedule has no trigger pattern. The controller adds only its output and dead-letter subjects.

## Webhooks

The controller validates the `webhooks` list in every `OctobaConfig`. It adds each webhook subject under the stream lease and writes the webhook routes to the `webhook-routes` ConfigMap in the Octoba namespace under the `routes.yaml` key. It keys the routes by the normalized repository URI from the config's `octoba.io/repo` annotation. The gateway reloads the mounted file. See [Webhooks](webhooks.md#routing).

The controller removes a config's routes when a user deletes the config or its webhook list changes. A failed config keeps its last good routes. The controller retries on the next event or resync. It records failures in logs and metrics.

## Dispatch

The controller creates one consumer per `OctobaConfig` and dispatches messages. See [Consumers](consumers.md). Only triggers have consumer filters. A config with schedules and no triggers has no consumer.

## Ownership

The controller owns the generated resources in repo namespaces and maintains the `webhook-routes` ConfigMap in the Octoba namespace. It sets an ownerReference to the `OctobaConfig` on each WorkflowTemplate, work ConfigMap, CronWorkflow, and the OpenCode Secret. It adds the standard labels and the repository annotation. It adopts a resource only when the labels and annotation match.

It deletes generated resources that the spec no longer produces, including CronWorkflows. When a user deletes the `OctobaConfig`, Kubernetes garbage collection deletes them. A finalizer deletes the consumer before the resource leaves the cluster.

## Status

The controller writes the consumer state to `OctobaConfig.status`. See [OctobaConfig](octoba-config.md#status).

## Permissions

The controller ServiceAccount can:

* get, list, and watch `OctobaConfig` in every namespace
* update `OctobaConfig` finalizers in every namespace
* update `OctobaConfig/status` in every namespace
* get the `cronworkflows.argoproj.io` CustomResourceDefinition
* create, get, list, update, and delete WorkflowTemplates, work ConfigMaps, CronWorkflows, and owned Secrets in repo namespaces
* create and get Workflows in repo namespaces
* get, create, update, and delete Leases in the Octoba namespace
* create, get, update, and delete the `webhook-routes` ConfigMap in the Octoba namespace
* read ConfigMaps, RoleBindings, and Secrets in the Octoba namespace and repo namespaces

The NATS credential needs stream read, stream info, stream update, consumer management, and dead-letter publish. See [Trust](cluster-config.md#trust).

## Failure Isolation

A failing config sets `Ready=False` on that `OctobaConfig`. It does not stop other configs or their dispatch. Readiness of the Deployment reflects the process, not the configs. A NATS outage does not stop the process. See [NATS Connection](nats-connection.md#controller-health).
