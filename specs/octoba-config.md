# OctobaConfig Specification

## Purpose

Define the `OctobaConfig` custom resource, its status, and the controller behavior that renders resources and consumes the stream. See [OctobaConfig Design](../docs/design/octoba-config.md) and [Controller Design](../docs/design/controller.md).

## Requirements

### Requirement: Custom Resource

The chart SHALL install the `octobaconfigs.octoba.io` custom resource definition at `octoba.io/v1alpha1`.

There MUST be one `OctobaConfig` per repository. It SHALL live in the repository's workflow namespace. Its name SHALL be the [repository identifier](config.md#requirement-repository-identity).

It SHALL carry `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/part-of: <identifier>`, and the `octoba.io/repo` annotation with the full host and path.

`spec` SHALL hold:

* `octobaNamespace` — required
* `image` — optional default image
* `model` — optional default model
* `deadLetter` — optional default dead letter
* `openCodeSecret` — optional OpenCode Secret name
* `secrets` — optional default Secret mounts
* `repos` — optional Git repositories
* `workflows` — required workflow list

Each workflow SHALL hold:

* `name` — required
* `subjects` — required
* `prompt` or `command` — exactly one
* `args` — optional
* `image`, `model`, `deadLetter`, `ttl`, `mutex`, `out`, `secrets` — optional

The CRD SHALL use the object form for every value. It MUST NOT accept the authoring string shorthands.

The CRD is alpha. Octoba SHALL NOT provide version conversion. A release MAY add, change, or remove fields.

#### Scenario: Valid resource is accepted

- GIVEN a valid `OctobaConfig` with one workflow
- WHEN the user creates it
- THEN the API server accepts it

#### Scenario: Missing required field is rejected

- GIVEN an `OctobaConfig` without `spec.workflows`
- WHEN the user creates it
- THEN the API server rejects it

#### Scenario: Authoring shorthand is rejected

- GIVEN a workflow `image` that holds a string instead of an object
- WHEN the user creates the resource
- THEN the API server rejects it

#### Scenario: One resource per repository

- GIVEN a repository with an applied config
- WHEN the resource is read
- THEN its name is the repository identifier
- AND it lives in the config namespace

### Requirement: Spec Conversion

[`octoba apply`](repository-apply.md#requirement-apply-command) SHALL convert [`.octoba/config.yaml`](config.md) to `OctobaConfig.spec`.

It SHALL:

* Expand every string shorthand to its object form
* Give every workflow an explicit `name`
* Copy the mapped subject pattern into `subjects` and remove repeats
* Move `namespace` to `metadata.namespace`
* Set `openCodeSecret` when any workflow has an effective model

#### Scenario: Shorthands are expanded

- GIVEN `image: ghcr.io/zon/octoba:1.2.3`
- WHEN apply converts the config
- THEN `spec.image` holds `repository: ghcr.io/zon/octoba` and `tag: 1.2.3`

#### Scenario: Map key becomes a subject

- GIVEN a config that maps `orders.created` to a workflow
- WHEN apply converts the config
- THEN the workflow `subjects` list starts with `orders.created`

#### Scenario: Workflow name is explicit

- GIVEN a workflow without `name`
- WHEN apply converts the config
- THEN the CR workflow `name` holds the derived default

### Requirement: Controller Reconciliation

The controller SHALL watch `OctobaConfig` resources across every namespace and process only those in `repoNamespaces`. It SHALL reconcile on every watch event and on a periodic resync.

For each resource, it SHALL:

1. Validate the spec, the `octoba-nats` Secret, the `octoba-git` Secret, the mounted Secrets, and the OpenCode Secret
2. Acquire the [stream lease](cluster-config.md#requirement-nats-stream)
3. Read the stream and reset activation sequences when the stream creation time differs from `status.epoch`
4. Add missing workflow, output, and dead-letter subjects
5. Render the WorkflowTemplates and work ConfigMaps
6. Create, update, or delete generated resources to match the spec
7. Write status
8. Create or replace the consumer
9. Release the lease

A failed step SHALL set `Ready=False` with a reason. It SHALL leave the last good resources in place. It SHALL NOT stop other resources or their dispatch.

The controller SHALL be the only component that updates the stream and manages consumers.

#### Scenario: Resource becomes ready

- GIVEN a valid `OctobaConfig`
- WHEN the controller reconciles it
- THEN it registers the subjects
- AND it creates the WorkflowTemplates and work ConfigMaps
- AND it creates the consumer
- AND it sets `Ready=True` with `reason: Reconciled`

#### Scenario: Invalid spec fails alone

- GIVEN two `OctobaConfig` resources and one has an invalid spec
- WHEN the controller reconciles
- THEN the invalid resource has `Ready=False` with `reason: Invalid`
- AND the valid resource has `Ready=True`
- AND dispatch for the valid resource continues

#### Scenario: Namespace leaves the list

- GIVEN a reconciled `OctobaConfig`
- WHEN its namespace leaves `repoNamespaces`
- THEN dispatch stops
- AND it sets `Ready=False` with `reason: NamespaceNotAllowed`
- AND it leaves the generated resources unchanged

#### Scenario: Missing Secret blocks readiness

- GIVEN a config that mounts a missing Secret
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: MissingSecret`
- AND it creates no WorkflowTemplate

#### Scenario: Name conflict is reported

- GIVEN a generated WorkflowTemplate name owned by another resource
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: NameConflict`
- AND it leaves the existing resource unchanged

#### Scenario: Stream rejects a subject

- GIVEN a subject that another stream captures
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: StreamRejectedSubject`
- AND it leaves the workflow resources unchanged

#### Scenario: Controller failure does not stop the process

- GIVEN a config with a failing reconcile
- WHEN the controller continues
- THEN its Deployment stays ready
- AND it retries the config on the next event or resync

### Requirement: Status

The controller SHALL write the applied state to `status`. [`octoba apply`](repository-apply.md#requirement-apply-command) SHALL read status and MUST NOT write it.

`status` SHALL hold:

* `observedGeneration` — the `metadata.generation` the status reflects
* `conditions` — one `Ready` condition
* `epoch` — the stream creation time the consumer was built against
* `consumer` — the durable consumer name
* `resume` — the next stream sequence
* `registeredSubjects` — subjects added to the stream
* `patterns` — each workflow's subject patterns with their activation sequences

The `Ready` condition SHALL carry a reason and a message. The reasons SHALL be:

* `Reconciled`
* `Invalid`
* `MissingSecret`
* `StreamRejectedSubject`
* `StreamEpochChanged`
* `ConsumerFailed`
* `NameConflict`
* `NamespaceNotAllowed`

`Ready` SHALL be true only after the controller registers the subjects, renders the resources, and reconciles the consumer.

#### Scenario: Status records the applied generation

- GIVEN a reconciled config
- WHEN its spec changes
- THEN `status.observedGeneration` changes after the controller reconciles the new generation

#### Scenario: Status holds activation sequences

- GIVEN a reconciled config with one pattern
- WHEN the status is read
- THEN it holds the stream epoch, the consumer name, and the pattern's activation sequence

### Requirement: Resource Set

The controller SHALL render these resources for each `OctobaConfig`:

* One WorkflowTemplate per workflow, named by the workflow name
* One work ConfigMap per workflow, named `<workflow-name>-work`
* One OpenCode Secret mount when `openCodeSecret` is set

The WorkflowTemplate SHALL run `octoba work` with the connection and limits from the [cluster config](cluster-config.md). It SHALL mount the work ConfigMap, the `octoba-nats` Secret, the configured Secrets, and `emptyDir` volumes at `/inputs`, `/outputs`, and `/workspace`. It SHALL mount the `octoba-git` Secret when the config lists repos. It SHALL mount the OpenCode Secret key when `openCodeSecret` is set.

The work ConfigMap SHALL hold the command, args, repos, outputs, and dead-letter settings. It MUST NOT hold Secret data.

The controller SHALL set an ownerReference to the `OctobaConfig` on each generated resource and on the OpenCode Secret. It SHALL add the standard labels and the repository annotation. It SHALL adopt a resource only when the labels and annotation match.

The controller SHALL delete generated resources that the spec no longer produces. The WorkflowTemplate SHALL set the TTL, mutex, and dead-letter retry settings from the spec.

#### Scenario: Templates are rendered

- GIVEN a config with one prompt workflow
- WHEN the controller reconciles
- THEN one WorkflowTemplate and one work ConfigMap exist in the config namespace
- AND the template runs `octoba work`
- AND it mounts the work ConfigMap and the `octoba-nats` Secret

#### Scenario: OpenCode mount is optional

- GIVEN a config without `openCodeSecret`
- WHEN the controller reconciles
- THEN the template does not mount an OpenCode Secret

#### Scenario: Generated resources are owned

- GIVEN a reconciled config
- WHEN a generated WorkflowTemplate is read
- THEN it carries an ownerReference to the `OctobaConfig`
- AND it carries the managed-by, part-of, and instance labels
- AND it carries the repository annotation

#### Scenario: Removed workflow is pruned

- GIVEN a config with two workflows and both are applied
- WHEN the config removes one workflow
- THEN the controller deletes its WorkflowTemplate and work ConfigMap
- AND the other workflow stays

#### Scenario: Resource size is checked

- GIVEN a rendered work ConfigMap larger than the Kubernetes limit
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Invalid`

### Requirement: Stream Subjects

The controller SHALL add these subjects to the [cluster config stream](cluster-config.md#requirement-nats-stream):

* Every workflow subject pattern
* Every output subject
* Every dead-letter subject

It MUST NOT remove a subject. It SHALL add only missing subjects. It SHALL hold the stream lease while it reads and updates the stream. It SHALL set `Ready=False` with `reason: StreamRejectedSubject` when the stream rejects a subject or pattern.

#### Scenario: Subjects are added once

- GIVEN a stream without `orders.created`, `orders.done`, and `orders.failed`
- AND a workflow with those input, output, and dead-letter subjects
- WHEN the controller reconciles
- THEN the stream holds all three
- AND a second reconcile adds none

#### Scenario: Subjects are never removed

- GIVEN a config whose subjects were added
- WHEN the config removes a subject
- THEN the stream still holds it

#### Scenario: Lease serializes updates

- GIVEN another controller holds the stream lease
- WHEN the controller reconciles
- THEN it waits for the lease
- AND it fails the reconcile when the lease is not free in time

### Requirement: Activation Sequences

The controller SHALL record an activation sequence for each subject pattern when it first applies the pattern. The sequence SHALL be `stream.State.LastSeq + 1` at that time.

A pattern that keeps its value SHALL keep its sequence. A new or changed pattern SHALL get a new sequence.

When the live stream creation time differs from `status.epoch`, the controller SHALL treat every pattern as new, record the new epoch, and replace the consumer.

`status` SHALL keep the sequences. A re-created `OctobaConfig` SHALL start every pattern at a new sequence.

#### Scenario: First apply records the epoch

- GIVEN a config applied against a stream
- WHEN the controller reconciles
- THEN `status.epoch` holds the stream creation time
- AND each pattern's sequence is the next stream sequence

#### Scenario: Unchanged pattern keeps its sequence

- GIVEN a pattern with sequence 40
- WHEN the user applies a config that keeps the pattern
- THEN the pattern keeps sequence 40

#### Scenario: Changed pattern gets a new sequence

- GIVEN a pattern with sequence 40
- WHEN the user changes the pattern
- THEN the new pattern gets the next stream sequence

#### Scenario: Recreated stream resets sequences

- GIVEN a config with an old epoch
- WHEN the stream is recreated
- THEN the controller records the new epoch
- AND every pattern gets a new sequence
- AND it replaces the consumer

### Requirement: Webhook Subjects

The controller SHALL watch the `webhooks` ConfigMap in the Octoba namespace. It SHALL add each repo and event subject to the stream under the stream lease. When a repo `events` list is empty, it SHALL add `github.<path>.>`.

It MUST NOT require a CLI command to add the subjects. It SHALL retry on a ConfigMap change and on resync. It SHALL record failures in logs and metrics.

#### Scenario: Webhook subjects are added

- GIVEN `webhooks.enabled: true` and a repo with `events: [push]`
- WHEN the controller reconciles the ConfigMap
- THEN the stream holds `github.<path>.push`

#### Scenario: Empty events adds a wildcard

- GIVEN a repo with an empty `events` list
- WHEN the controller reconciles
- THEN the stream holds `github.<path>.>`

#### Scenario: No command is needed

- GIVEN an installed chart with webhooks enabled
- WHEN the user does not run any command
- THEN the controller adds the webhook subjects

### Requirement: Lifecycle

A finalizer SHALL stop dispatch and delete the consumer before the resource leaves the cluster.

Kubernetes garbage collection SHALL delete the generated resources when the user deletes the `OctobaConfig`.

The controller MUST NOT remove stream subjects, the `octoba-git` Secret, or chart resources when it deletes a config.

#### Scenario: Delete removes the consumer

- GIVEN a reconciled config
- WHEN the user deletes the `OctobaConfig`
- THEN the finalizer deletes the consumer
- AND the generated resources are removed

#### Scenario: Delete keeps shared resources

- GIVEN a reconciled config
- WHEN the user deletes the `OctobaConfig`
- THEN the stream subjects stay
- AND the `octoba-git` Secret stays
- AND the chart resources stay
