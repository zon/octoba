# Schedule Design

How Octoba runs a workflow on a cron schedule.

## Config

`.octoba/config.yaml` holds `schedule` as a map from a cron expression to a workflow. A [trigger](config.md#triggers) maps a subject pattern to a workflow. Both use the same [workflow](config.md#workflow) fields.

```yaml
schedule:
  "0 9 * * 1-5":
    name: weekday-report
    prompt: Summarize yesterday's orders
  "@hourly":
    command: [./sync.sh]
```

The key uses the [Argo Workflows cron schedule](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/) syntax. Octoba uses UTC unless a `TZ=` or `CRON_TZ=` prefix sets the timezone. The key must not be empty.

The value is a workflow. A schedule's workflow:

* Must not set `subjects`
* Must not set `input`
* Must not use input mapping in `prompt`, `command`, `args`, or an output `default`
* May set `deadLetter`, `out`, `ttl`, `mutex`, `secrets`, `image`, `model`, `prompt`, `command`, and `args`

A schedule uses the top-level `repos`.

A schedule has no source message. Its workflow command does not receive `/inputs/body.json` or `/inputs/headers.json`.

A cron key holds one workflow. Two different keys can fire at the same time.

## Naming

A schedule name must be at most 52 characters. Argo names each run by appending a suffix to the CronWorkflow name. The result must fit 63 characters.

The name is the WorkflowTemplate and CronWorkflow name. Set an explicit name to keep it when the cron changes. See [Workflow Naming](config.md#workflow) for the default and truncation rules.

A name must be unique across triggers and schedules.

## OctobaConfig

[`octoba apply`](commands.md#octoba-apply) converts the `schedule` map to a `spec.schedule` list. Each entry holds `name`, `cron`, and the workflow fields.

The controller renders the list with the other generated resources. `Ready=True` means every rendered schedule resource exists.

## CronWorkflow

The controller creates one Argo `CronWorkflow` for each schedule entry.

| Field | Value |
|---|---|
| `metadata.name` | The workflow name, at most 52 characters |
| `metadata.namespace` | The config namespace |
| `metadata.labels` | The standard Octoba labels, including `app.kubernetes.io/component: schedule` |
| `metadata.annotations` | The repository annotation |
| `metadata.ownerReferences` | The `OctobaConfig` |
| `spec.schedules` | The cron expression without a timezone prefix |
| `spec.timezone` | The key timezone, or `UTC` |
| `spec.concurrencyPolicy` | `Forbid` |
| `spec.workflowSpec.workflowTemplateRef.name` | The workflow name |
| `spec.workflowSpec.arguments.parameters` | `namespace` and `name` |

`namespace` is the config namespace and `name` is the workflow name.

The schedule's template passes `{{workflow.name}}` as the run name. Argo adds a timestamp suffix to the run name, so every run has a unique value.

Octoba sets `spec.schedules` and `spec.timezone`. The `spec.schedules` field requires Argo Workflows 3.6 or later. See [Argo Workflows CronWorkflows](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/).

`concurrencyPolicy: Forbid` skips a run when the previous run is still active. A workflow `mutex` still serializes the run with other workflows. `startingDeadlineSeconds` stays at Argo's default, so a run missed while the controller is down is not caught up.

Argo's successful and failed history limits stay at their defaults. The workflow `ttl` also applies to each run. See [Argo Workflows](argo.md#workflows).

The CronWorkflow carries the `OctobaConfig` ownerReference. Kubernetes garbage collection removes it, and Argo removes the Workflows it started. Removing a schedule entry from the config does the same.

## Reconcile

The controller reconciles a CronWorkflow like a WorkflowTemplate and work ConfigMap. It validates each cron expression as [Argo Workflows](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/) does and validates the schedule fields. It checks the CronWorkflow CRD when the spec has a schedule. It creates, updates, or deletes CronWorkflows to match the spec. It sets `Ready=False` with `NameConflict` when a generated name belongs to another config.

When a CronWorkflow write fails, the controller sets `Ready=False` with `Invalid`. The controller retries on the next event or resync.

The controller recreates a CronWorkflow that someone deletes outside Octoba on the next reconcile or resync. It does not watch CronWorkflows.

## Work

The schedule's WorkflowTemplate passes the run name, namespace, workflow name, and retry number to [`octoba work`](work.md#input). It uses `{{workflow.name}}` for the run name. The work ConfigMap holds the cron expression, which selects schedule mode.

`octoba work` connects to NATS for outputs and dead letters. It does not fetch a source message or resolve input mapping.

The output message ID uses the run name. See [Work](work.md#output) for output dedupe.

## Dead Letter

A schedule has only the work failure phase. It has no dispatch phase.

On the last attempt, `octoba work` publishes a dead letter with `failure.phase: work`, `failure.schedule`, and `failure.run`. It omits the source `message` object. See [Dead Letter](dead-letter.md#schedule).

The controller adds the schedule's dead-letter subject to the stream. See [Controller](controller.md#reconcile).

## Delete

[`octoba delete`](commands.md#octoba-delete) deletes the `OctobaConfig`. Garbage collection removes its CronWorkflows and the Workflows those CronWorkflows started. Workflows from triggers stay.

## Non-Goals

* Manual runs or backfill
* Suspending a schedule without removing it
* More than one workflow per cron key
