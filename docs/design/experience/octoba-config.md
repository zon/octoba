# OctobaConfig Design

The `OctobaConfig` custom resource holds one repository config. [`.octoba/config.yaml`](config.md) is the schema for that config. [`octoba apply`](commands.md#octoba-apply) validates it and converts it to this resource.

## Alpha

The CRD is `octoba.io/v1alpha1`. It has no compatibility promise. A release may add, change, or remove fields. Users author [`.octoba/config.yaml`](config.md). The CR is an internal API.

Octoba does not convert between versions. Upgrade by re-running [`octoba apply`](commands.md#octoba-apply), or delete and re-create the resource. Octoba loses any field the new schema drops. Octoba has no conversion webhook.

The schema stays simple. It defines types, required fields, and simple ranges. It does not encode every validation rule. The controller checks the rest. See [Validation](#validation).

## Object

The chart installs the `octobaconfigs.octoba.io` CRD. Each repository has one `OctobaConfig`. It lives in the repository's workflow namespace. Its name is the [repository identifier](commands.md#octoba-apply).

```yaml
apiVersion: octoba.io/v1alpha1
kind: OctobaConfig
metadata:
  name: zon-octoba-1a2b3c4d
  namespace: shop
  labels:
    app.kubernetes.io/managed-by: Octoba
    app.kubernetes.io/part-of: zon-octoba-1a2b3c4d
  annotations:
    octoba.io/repo: github.com/zon/octoba
spec:
  octobaNamespace: octoba
  image:
    repository: ghcr.io/zon/octoba
    tag: 1.2.3
  publishImage:
    repository: ghcr.io/zon/octoba
    tag: 1.2.3
  model: anthropic/claude-sonnet-5-5
  schemas:
    order:
      type: object
      properties:
        id: {type: string}
  deadLetter:
    subject: orders.failed
    attempts: 2
  openCodeSecret: zon-octoba-1a2b3c4d-opencode
  secrets:
  - name: shared
    destDir: /etc/octoba/secrets/shared
  git:
    user:
      name: ralph-zon[bot]
      email: ralph-zon[bot]@users.noreply.github.com
  repos:
  - uri: github.com/zon/octoba
    dir: octoba
    workingDir: true
  webhooks:
  - subject: github.zon/octoba.pr-comment
    events: [issue_comment]
    filters:
      require:
      - path: sender.login
        values: [zon]
  triggers:
  - name: zon-octoba-1a2b3c4d-orders-created
    subjects: [orders.created]
    input:
      schema: order
    command: [./run.sh]
    out:
    - subject: orders.done
      schema: order
  schedule:
  - name: weekday-report
    cron: "0 9 * * 1-5"
    prompt: Summarize yesterday's orders
```

The resource is rigid. It uses objects, not strings. It lists triggers and schedules, not maps. It names every workflow.

`metadata.namespace` replaces the config `namespace`. `spec.octobaNamespace` names the chart release namespace.

## Spec

`spec` holds the resolved repository config. It keeps the root defaults that a workflow may override.

| Field | Required | Use |
|---|---|---|
| `octobaNamespace` | yes | Namespace holding the cluster config and the stream lease |
| `image` | no | Default work image |
| `publishImage` | no | Image for [`octoba publish`](commands.md#octoba-publish-subject-file) Workflows |
| `model` | no | Default OpenCode model |
| `schemas` | no | Named JSON Schema documents |
| `deadLetter` | no | Default dead-letter settings |
| `openCodeSecret` | no | Existing OpenCode Secret to mount |
| `secrets` | no | Default Secret mounts |
| `git` | no | Git author and committer identity for workflows |
| `repos` | no | Git repositories the work step clones |
| `webhooks` | no | GitHub webhook filter list |
| `triggers` | no | Subject-triggered workflow list |
| `schedule` | no | Cron-scheduled workflow list |

A config holds at least one trigger, schedule, or webhook. The CRD allows each list to be empty. The controller rejects a resource with none.

`image` and `publishImage` hold `repository` and `tag`. `deadLetter` holds `subject` and `attempts`. `schemas` maps a name to a JSON Schema document. [`octoba apply`](commands.md#octoba-apply) reads a schema file and stores the document, so `spec.schemas` never holds a path. `secrets` entries hold `name`, `destFile`, and `destDir`. `git.user` holds the resolved `name` and `email`, defaulting to `ralph-zon[bot]` and `ralph-zon[bot]@users.noreply.github.com`. `repos` entries hold `uri`, `dir`, `branch`, `workingDir`, and `githubInstallationId`.

A webhook holds:

| Field | Required | Use |
|---|---|---|
| `subject` | yes | Target NATS subject |
| `events` | no | GitHub event names. Empty matches every event |
| `filters` | no | `require` and `reject` payload filters |

A webhook subject is exact. It cannot contain `*` or `>`. The event names and filters use the rules in [Config Webhooks](config.md#webhooks). The controller adds each webhook subject to the stream and publishes the config's routes to the webhook gateway. See [Webhooks](webhooks.md#routing).

A trigger holds:

| Field | Required | Use |
|---|---|---|
| `name` | yes | Workflow name and generated resource name, at most 63 characters |
| `subjects` | yes | Subject patterns that trigger the workflow |
| `input` | no | Names the schema that validates the source body |
| `prompt` | one of | OpenCode prompt |
| `command` | one of | Workflow command |
| `args` | no | Command arguments |
| `image` | no | Overrides the root image |
| `model` | no | Overrides the root model |
| `deadLetter` | no | Overrides the root dead letter. `null` disables it |
| `ttl` | no | Overrides the cluster workflow TTL |
| `mutex` | no | Runs workflows that share the name one at a time |
| `out` | no | Outputs |
| `secrets` | no | Adds to or overrides the root mounts |

A schedule holds the same fields, with `cron` instead of `subjects`:

| Field | Required | Use |
|---|---|---|
| `name` | yes | Workflow name, WorkflowTemplate name, and CronWorkflow name, at most 52 characters |
| `cron` | yes | Cron expression that starts the workflow |
| `prompt` | one of | OpenCode prompt |
| `command` | one of | Workflow command |
| `args` | no | Command arguments |
| `image`, `model`, `deadLetter`, `ttl`, `mutex`, `out`, `secrets` | no | As for a trigger |

`out` entries hold `subject`, `env`, `file`, `default`, `schema`, and `fanout`. `schema` names a document in `spec.schemas`. `fanout` publishes one message for each item of an array output. See [Schema](schema.md#output) for the array schema rule.

A workflow sets exactly one of `prompt` and `command`. `prompt` and `args` are mutually exclusive. A schedule cannot use input mapping. It must not set `subjects` or `input`.

The CRD schema checks field types, required fields, and simple ranges. The controller checks cross-object rules. See [Validation](#validation).

The CRD treats each `schemas` entry as an open object and preserves every JSON Schema keyword.

## Status

The controller owns `status`. [`octoba apply`](commands.md#octoba-apply) reads it and does not write it.

```yaml
status:
  observedGeneration: 3
  conditions:
  - type: Ready
    status: "True"
    reason: Reconciled
    message: Applied 1 trigger and 1 schedule
    lastTransitionTime: "2026-12-08T12:00:00Z"
  epoch: "2026-12-08T12:00:00Z"
  consumer: octoba-1a2b3c4d
  resume: 42
  registeredSubjects: [orders.created, orders.done, orders.failed]
  patterns:
    zon-octoba-1a2b3c4d-orders-created:
      orders.created: 40
```

| Field | Use |
|---|---|
| `observedGeneration` | The `metadata.generation` the status reflects |
| `conditions` | `Ready` and its reason |
| `epoch` | Stream creation time the consumer uses |
| `consumer` | Durable consumer name on the stream |
| `resume` | Next stream sequence for a missing consumer |
| `registeredSubjects` | Subjects the controller added to the stream |
| `patterns` | Activation sequence for each trigger pattern |

The controller sets `Ready=True` only after it registers the subjects, renders the resources, and reconciles the consumer. The rendered resources include CronWorkflows. The controller sets `Ready=False` with `Invalid` when the `CronWorkflow` CRD is missing.

| Reason | Meaning |
|---|---|
| `Reconciled` | The config is ready |
| `Invalid` | The spec failed validation or the API rejected a rendered resource |
| `Error` | A Kubernetes or internal failure stopped reconciliation. The controller retries |
| `MissingSecret` | A required Secret or key is missing |
| `StreamRejectedSubject` | The stream rejected a subject or pattern |
| `StreamEpochChanged` | The stream is new, so the controller is rebuilding the consumer |
| `ConsumerFailed` | The controller could not create or replace the consumer |
| `NameConflict` | A generated resource name belongs to another config |
| `NamespaceNotAllowed` | The chart does not grant the controller access to the namespace |

The controller retries every failure on the next event or resync. A failed config does not stop other configs. See [Controller](controller.md#failure-isolation).

[`octoba apply`](commands.md#octoba-apply) treats `Invalid`, `MissingSecret`, `StreamRejectedSubject`, `NameConflict`, and `NamespaceNotAllowed` as final. It fails instead of waiting for the timeout.

## Lifecycle

The controller adds an ownerReference to every WorkflowTemplate, work ConfigMap, CronWorkflow, and OpenCode Secret it manages. When a user deletes the `OctobaConfig`, Kubernetes garbage collection removes them. Removing a CronWorkflow also removes the Workflows it started.

A finalizer stops dispatch and deletes the consumer before the resource leaves the cluster. It does not remove stream subjects, the `octoba-git` Secret, or chart resources.

[`octoba delete`](commands.md#octoba-delete) deletes the `OctobaConfig` and waits for the finalizer.

## Validation

[`octoba apply`](commands.md#octoba-apply) validates the repository config before it writes the CR. The controller validates the CR again, because the CR can change without apply.

Apply checks:

* Field values, defaults, and mutual exclusion
* At least one trigger, schedule, or webhook
* Webhook subjects, event names, and filter entries
* Workflow name uniqueness across triggers and schedules
* Trigger names at most 63 characters and schedule names at most 52 characters
* Cron grammar for every schedule
* That a schedule sets no `subjects` or `input` and uses no input mapping
* Output and dead-letter rules
* That every schema file stays in the repository and parses
* That every schema document compiles and every input or output names an existing schema
* That a fanout output schema allows arrays
* Secret existence and keys, including the `octoba-nats` Secret
* The `namespace` is in `repoNamespaces`
* The CR fits the Kubernetes object size limit

The controller checks:

* The workflow namespace is one the chart grants access to
* Webhook subjects are exact subjects, and event names and filter entries are valid
* Workflow names are valid Kubernetes names and are unique across triggers and schedules
* Trigger names are at most 63 characters and schedule names at most 52
* Cron grammar for every schedule
* That a schedule sets no `subjects` or `input` and uses no input mapping
* That every schema document compiles and every input or output names an existing schema
* That a fanout output schema allows arrays
* The `CronWorkflow` CRD exists when the spec has a schedule
* Another config does not own a generated resource name
* The `octoba-nats` Secret exists in the workflow namespace
* The `octoba-git` Secret has the keys the repos need
* The mounted Secrets exist and hold the named keys
* The OpenCode Secret exists when `openCodeSecret` names a Secret
* The stream accepts every subject and pattern
* The API accepts every CronWorkflow

The controller sets `Ready=False` with a reason when a check fails. Apply prints the condition while it waits for `Ready`.

## Size

The CR must fit the Kubernetes object size limit. Apply errors before it writes an oversized CR. The controller reports `Invalid` when rendered resources are larger than their limits. The size check covers `schemas` and the resources for triggers and schedules.
