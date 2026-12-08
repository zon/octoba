# OctobaConfig Design

The `OctobaConfig` custom resource holds one repository config. [`.octoba/config.yaml`](config.md) is the authoring schema. [`octoba apply`](commands.md#octoba-apply) validates it and converts it to this resource.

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
  model: anthropic/claude-sonnet-5-5
  deadLetter:
    subject: orders.failed
    attempts: 2
  openCodeSecret: zon-octoba-1a2b3c4d-opencode
  secrets:
  - name: shared
    destDir: /etc/octoba/secrets/shared
  repos:
  - uri: github.com/zon/octoba
    dir: octoba
    workingDir: true
  workflows:
  - name: zon-octoba-1a2b3c4d-orders-created
    subjects: [orders.created]
    command: [./run.sh]
    out:
    - subject: orders.done
```

The resource is rigid. It uses objects, not strings. It lists workflows, not a map. It names every workflow.

`metadata.namespace` replaces the config `namespace`. `spec.octobaNamespace` names the chart release namespace.

## Spec

`spec` holds the resolved repository config. It keeps the root defaults that a workflow may override.

| Field | Required | Use |
|---|---|---|
| `octobaNamespace` | yes | Namespace holding the cluster config and the stream lease |
| `image` | no | Default workflow image |
| `model` | no | Default OpenCode model |
| `deadLetter` | no | Default dead-letter settings |
| `openCodeSecret` | no | Existing OpenCode Secret to mount |
| `secrets` | no | Default Secret mounts |
| `repos` | no | Git repositories the work step clones |
| `workflows` | yes | Workflow list |

`image` holds `repository` and `tag`. `deadLetter` holds `subject` and `attempts`. `secrets` entries hold `name`, `destFile`, and `destDir`. `repos` entries hold `uri`, `dir`, `workingDir`, and `githubInstallationId`.

A workflow holds:

| Field | Required | Use |
|---|---|---|
| `name` | yes | Workflow name and generated resource name |
| `subjects` | yes | Subject patterns that trigger the workflow |
| `prompt` | one of | OpenCode prompt |
| `command` | one of | Workflow command |
| `args` | no | Command arguments |
| `image` | no | Overrides the root image |
| `model` | no | Overrides the root model |
| `deadLetter` | no | Overrides the root dead letter. `null` disables it |
| `ttl` | no | Overrides the cluster workflow TTL |
| `mutex` | no | Serializes workflows that share the name |
| `out` | no | Outputs |
| `secrets` | no | Adds to or overrides the root mounts |

A workflow sets exactly one of `prompt` and `command`. `prompt` and `args` are mutually exclusive.

The CRD schema checks field types, required fields, and simple ranges. The controller checks cross-object rules. See [Validation](#validation).

## Status

The controller owns `status`. [`octoba apply`](commands.md#octoba-apply) reads it and does not write it.

```yaml
status:
  observedGeneration: 3
  conditions:
  - type: Ready
    status: "True"
    reason: Reconciled
    message: Applied 1 workflow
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
| `epoch` | Stream creation time the consumer was built against |
| `consumer` | Durable consumer name on the stream |
| `resume` | Next stream sequence for a missing consumer |
| `registeredSubjects` | Subjects the controller added to the stream |
| `patterns` | Activation sequence for each workflow pattern |

The controller sets `Ready=True` only after it registers the subjects, renders the resources, and reconciles the consumer.

| Reason | Meaning |
|---|---|
| `Reconciled` | The config is ready |
| `Invalid` | The spec failed validation |
| `MissingSecret` | A required Secret or key is missing |
| `StreamRejectedSubject` | The stream rejected a subject or pattern |
| `StreamEpochChanged` | The stream is new, so the controller is rebuilding the consumer |
| `ConsumerFailed` | The controller could not create or replace the consumer |
| `NameConflict` | A generated resource name belongs to another config |
| `NamespaceNotAllowed` | The chart does not grant the controller access to the namespace |

The controller retries every failure on the next event or resync. A failed config does not stop other configs. See [Controller](controller.md#failure-isolation).

[`octoba apply`](commands.md#octoba-apply) treats `Invalid`, `MissingSecret`, `StreamRejectedSubject`, `NameConflict`, and `NamespaceNotAllowed` as final. It fails instead of waiting for the timeout.

## Lifecycle

The controller adds an ownerReference to every WorkflowTemplate, work ConfigMap, and OpenCode Secret it manages. When a user deletes the `OctobaConfig`, Kubernetes garbage collection removes them.

A finalizer stops dispatch and deletes the consumer before the resource leaves the cluster. It does not remove stream subjects, the `octoba-git` Secret, or chart resources.

[`octoba delete`](commands.md#octoba-delete) deletes the `OctobaConfig` and waits for the finalizer.

## Validation

[`octoba apply`](commands.md#octoba-apply) validates the authoring config before it writes the CR. The controller validates the CR again, because the CR can change without apply.

Apply checks:

* Field values, defaults, and mutual exclusion
* Workflow name uniqueness in the CR
* Output and dead-letter rules
* Secret existence and keys, including the `octoba-nats` Secret
* The `namespace` is in `repoNamespaces`
* The CR fits the Kubernetes object size limit

The controller checks:

* The workflow namespace is one the chart grants access to
* Workflow names are unique in the CR
* A generated resource name is not owned by another config
* The `octoba-nats` Secret exists in the workflow namespace
* The `octoba-git` Secret has the keys the repos need
* The mounted Secrets exist and hold the named keys
* The OpenCode Secret exists when `openCodeSecret` is set
* The stream accepts every subject and pattern

A failed check sets `Ready=False` with a reason. Apply prints the condition when it waits for `Ready`.

## Size

The CR must fit the Kubernetes object size limit. Apply errors before it writes an oversized CR. The controller reports `Invalid` when rendered resources exceed their limits.
