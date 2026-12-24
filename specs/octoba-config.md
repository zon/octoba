# OctobaConfig Specification

## Purpose

Define the `OctobaConfig` custom resource, its status, and the controller behavior that renders WorkflowTemplates, work ConfigMaps, CronWorkflows, webhook routes, and the stream consumer. See [OctobaConfig Design](../docs/design/experience/octoba-config.md), [Controller Design](../docs/design/experience/controller.md), and [Schedule Design](../docs/design/experience/schedule.md).

## Requirements

### Requirement: Custom Resource

The chart SHALL install the `octobaconfigs.octoba.io` custom resource definition at `octoba.io/v1alpha1`.

There MUST be one `OctobaConfig` per repository. It SHALL live in the repository's workflow namespace. Its name SHALL be the [repository identifier](config.md#requirement-repository-identity).

It SHALL carry `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/part-of: <identifier>`, and the `octoba.io/repo` annotation with the full host and path.

`spec` SHALL hold:

* `octobaNamespace` — required
* `image` — optional default image
* `publishImage` — optional image for `octoba publish` Workflows
* `model` — optional default model
* `schemas` — optional named JSON Schema documents
* `deadLetter` — optional default dead letter
* `openCodeSecret` — optional OpenCode Secret name
* `secrets` — optional default Secret mounts
* `git` — optional Git user identity
* `repos` — optional Git repositories
* `webhooks` — optional GitHub webhook list
* `triggers` — optional subject-triggered workflow list
* `schedule` — optional cron-scheduled workflow list

A resource MUST hold at least one trigger, schedule, or webhook. The CRD MAY allow each list to be empty. The controller MUST reject a resource with none.

Each webhook SHALL hold:

* `subject` — required exact NATS subject
* `events` — optional GitHub event names. Empty matches every event
* `filters` — optional `require` and `reject` payload filters

A webhook subject MUST NOT contain `*` or `>`. Event names and filters SHALL use the rules in [Config Webhooks](config.md#requirement-webhooks). The controller adds each webhook subject to the stream and publishes the config's routes to the gateway. See [Webhook Routes](#requirement-webhook-routes).

Each trigger SHALL hold:

* `name` — required
* `subjects` — required
* `input` — optional schema reference
* `prompt` or `command` — exactly one
* `args` — optional
* `image`, `model`, `deadLetter`, `ttl`, `mutex`, `out`, `secrets` — optional

Each schedule SHALL hold:

* `name` — required
* `cron` — required
* `prompt` or `command` — exactly one
* `args` — optional
* `image`, `model`, `deadLetter`, `ttl`, `mutex`, `out`, `secrets` — optional

A schedule MUST NOT hold `subjects` or `input`, and it MUST NOT use input mapping.

The CRD SHALL use the object form for every value. It MUST NOT accept the authoring string shorthands. It SHALL hold the webhook, trigger, and schedule lists.

The CRD is alpha. Octoba SHALL NOT provide version conversion. A release MAY add, change, or remove fields.

`schemas` SHALL map a name to a JSON Schema document. It MUST hold documents, never file paths. The CRD SHALL treat each entry as an open object and preserve every JSON Schema keyword. See [Schema Documents](schema.md#requirement-schema-documents).

`out` entries SHALL hold `subject`, `env`, `file`, `default`, `schema`, and `fanout`. A `schema` SHALL name a document in `spec.schemas`. A fanout output schema SHALL allow arrays. See [Output Validation](schema.md#requirement-output-validation).

#### Scenario: Valid trigger resource is accepted

- GIVEN a valid `OctobaConfig` with one trigger
- WHEN the user creates it
- THEN the API server accepts it

#### Scenario: Valid schedule resource is accepted

- GIVEN a valid `OctobaConfig` with one schedule
- WHEN the user creates it
- THEN the API server accepts it

#### Scenario: Valid webhook resource is accepted

- GIVEN a valid `OctobaConfig` with one webhook
- WHEN the user creates it
- THEN the API server accepts it

#### Scenario: Missing required field is rejected

- GIVEN an `OctobaConfig` without `spec.octobaNamespace`
- WHEN the user creates it
- THEN the API server rejects it

#### Scenario: Empty workflow lists are rejected

- GIVEN an `OctobaConfig` with no `spec.webhooks`, `spec.triggers`, or `spec.schedule`
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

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
* Give every trigger and schedule an explicit `name`
* Copy each `webhooks` map key into its webhook `subject`
* Copy the mapped subject pattern into the trigger `subjects` and remove repeats
* Copy each schedule cron key into `cron`
* Load each schema file, then copy the documents, each trigger `input`, and each output `schema` into the CR
* Move `namespace` to `metadata.namespace`
* Set `publishImage` to the plain Octoba image when the config omits it
* Set `git.user.name` and `git.user.email` to the configured values or their defaults
* Set `openCodeSecret` when any trigger or schedule has an effective model

#### Scenario: Shorthands are expanded

- GIVEN `image: ghcr.io/zon/octoba:1.2.3`
- WHEN apply converts the config
- THEN `spec.image` holds `repository: ghcr.io/zon/octoba` and `tag: 1.2.3`

#### Scenario: Publish image defaults during conversion

- GIVEN a config without `publishImage` and a CLI version `v1.2.3-d42`
- WHEN apply converts the config
- THEN `spec.publishImage` holds `repository: ghcr.io/zon/octoba` and `tag: 1.2.3-d42`

#### Scenario: Trigger map key becomes a subject

- GIVEN a config that maps `orders.created` to a trigger
- WHEN apply converts the config
- THEN the trigger `subjects` list starts with `orders.created`

#### Scenario: Webhook map key becomes a subject

- GIVEN a config that maps `github.zon/octoba.pr-comment` to a webhook
- WHEN apply converts the config
- THEN `spec.webhooks[].subject` holds `github.zon/octoba.pr-comment`
- AND its events and filters are copied

#### Scenario: Schedule map key becomes a cron

- GIVEN a config that maps `"0 9 * * 1-5"` to a schedule
- WHEN apply converts the config
- THEN the schedule `cron` holds `"0 9 * * 1-5"`

#### Scenario: Schema file becomes a document

- GIVEN a config with `schemas.invoice: schemas/invoice.json`
- WHEN apply converts the config
- THEN `spec.schemas.invoice` holds the file's document
- AND it does not hold the file path

#### Scenario: Workflow schema references are copied

- GIVEN a trigger with `input.schema: order`
- AND an output with `schema: invoice`
- WHEN apply converts the config
- THEN `spec.triggers[].input.schema` holds `order`
- AND `spec.triggers[].out[].schema` holds `invoice`

#### Scenario: Workflow name is explicit

- GIVEN a trigger or schedule without `name`
- WHEN apply converts the config
- THEN its CR `name` holds the derived default

#### Scenario: Git identity defaults during conversion

- GIVEN a config without `git`
- WHEN apply converts the config
- THEN `spec.git.user.name` holds `ralph-zon[bot]`
- AND `spec.git.user.email` holds `ralph-zon[bot]@users.noreply.github.com`

#### Scenario: Git identity overrides are converted

- GIVEN a config with `git.user.name` and `git.user.email`
- WHEN apply converts the config
- THEN `spec.git.user` holds the configured name and email

### Requirement: Spec Validation

`octoba apply` SHALL validate the authoring config before it writes the resource. The controller SHALL validate the resource again.

The controller SHALL reject a resource when:

* It holds no webhook, trigger, or schedule
* A webhook subject is not exact, or an event name or filter entry is invalid
* A trigger or schedule name is not a valid Kubernetes name
* A trigger or schedule name is not unique across both lists
* A trigger name exceeds 63 characters or a schedule name exceeds 52 characters after normalization
* A schedule holds `subjects` or `input`, or uses input mapping
* A schedule cron expression is invalid
* A `git.user.name` or `git.user.email` value is empty
* A schema document does not compile, or an input or output names a missing schema
* A fanout output schema conflicts with an array
* The `CronWorkflow` CRD is missing when the spec holds a schedule
* A required Secret or key is missing

A rejected resource SHALL set `Ready=False` with a reason and leave the last good resources in place.

#### Scenario: Invalid schedule cron

- GIVEN an `OctobaConfig` with a schedule whose `cron` is invalid
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`
- AND it creates no CronWorkflow

#### Scenario: Invalid webhook is rejected

- GIVEN an `OctobaConfig` whose webhook names a wildcard subject or has an invalid event or filter
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: Empty Git user identity is rejected

- GIVEN an `OctobaConfig` with an empty `git.user.name` or `git.user.email`
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: Name is too long for a schedule

- GIVEN a schedule name longer than 52 characters
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: Invalid workflow name

- GIVEN a trigger or schedule name that is not a valid Kubernetes name
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`
- AND it creates no WorkflowTemplate, work ConfigMap, or CronWorkflow

#### Scenario: Invalid schema document

- GIVEN an `OctobaConfig` whose `spec.schemas` holds a document that does not compile
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`
- AND it creates no WorkflowTemplate, work ConfigMap, or CronWorkflow

#### Scenario: Missing schema reference

- GIVEN an `OctobaConfig` whose trigger input or output names a schema not in `spec.schemas`
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: Fanout schema conflict

- GIVEN an `OctobaConfig` with a fanout output whose schema type is `object`
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: Schedule input is rejected

- GIVEN an `OctobaConfig` whose schedule sets `input`
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

#### Scenario: CronWorkflow CRD is missing

- GIVEN an `OctobaConfig` with a schedule
- AND a cluster without the `CronWorkflow` CRD
- WHEN the controller reconciles it
- THEN it sets `Ready=False` with `reason: Invalid`

### Requirement: Controller Reconciliation

The controller SHALL watch `OctobaConfig` resources across every namespace and process only those in `repoNamespaces`. It SHALL reconcile on every watch event and on a periodic resync.

For each resource, it SHALL:

1. Validate the spec, the schema documents, the webhooks, the `octoba-nats` Secret, the `octoba-git` Secret, the mounted Secrets, the OpenCode Secret, and the `CronWorkflow` CRD when the spec holds a schedule
2. Acquire the [stream lease](cluster-config.md#requirement-nats-stream)
3. Read the stream and reset activation sequences when the stream creation time differs from `status.epoch`
4. Add missing trigger patterns, trigger output subjects, trigger dead-letter subjects, schedule output subjects, schedule dead-letter subjects, and webhook subjects
5. Render the WorkflowTemplates, work ConfigMaps, and CronWorkflows for every trigger and schedule
6. Update the `webhook-routes` ConfigMap with the routes for valid configs
7. Create, update, or delete generated resources to match the spec
8. Write status
9. Create or replace the consumer when the config has triggers, otherwise delete it
10. Release the lease

A failed step SHALL set `Ready=False` with a reason. It SHALL leave the last good resources in place. It SHALL NOT stop other resources or their dispatch.

The controller SHALL be the only component that updates the stream and manages consumers.

#### Scenario: Resource becomes ready

- GIVEN a valid `OctobaConfig`
- WHEN the controller reconciles it
- THEN it registers the subjects
- AND it creates the WorkflowTemplates, work ConfigMaps, and CronWorkflows
- AND it creates the consumer when the config has triggers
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
- AND it creates no WorkflowTemplate, work ConfigMap, or CronWorkflow

#### Scenario: Transient failure is retried

- GIVEN a config and a Kubernetes or internal failure during reconciliation
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Error`
- AND it retries on the next event or resync

#### Scenario: Name conflict is reported

- GIVEN a generated WorkflowTemplate, work ConfigMap, or CronWorkflow name owned by another resource
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: NameConflict`
- AND it leaves the existing resource unchanged

#### Scenario: Schedule write failure is reported

- GIVEN a schedule whose CronWorkflow the API rejects
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Error`
- AND it retries on the next event or resync

#### Scenario: Stream rejects a subject

- GIVEN a subject that another stream captures
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: StreamRejectedSubject`
- AND it leaves the workflow resources unchanged

#### Scenario: Deleted CronWorkflow is recreated

- GIVEN a reconciled schedule
- WHEN its CronWorkflow is deleted outside Octoba
- THEN the controller recreates it on the next reconcile or resync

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
* `patterns` — each trigger's subject patterns with their activation sequences

The `Ready` condition SHALL carry a reason and a message. The reasons SHALL be:

* `Reconciled`
* `Invalid`
* `Error`
* `MissingSecret`
* `StreamRejectedSubject`
* `StreamEpochChanged`
* `ConsumerFailed`
* `NameConflict`
* `NamespaceNotAllowed`

`Ready` SHALL be true only after the controller registers the subjects, renders the resources, creates the CronWorkflows, and reconciles the consumer. A config with schedules and no triggers has no consumer.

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

* One WorkflowTemplate per trigger and schedule, named by the workflow name
* One work ConfigMap per trigger and schedule, named `<workflow-name>-work`
* One CronWorkflow per schedule, named by the schedule name
* One OpenCode Secret mount when `openCodeSecret` is set

The WorkflowTemplate SHALL run `octoba work` with the connection and limits from the [cluster config](cluster-config.md). It SHALL mount the work ConfigMap, the `octoba-nats` Secret, the configured Secrets, and `emptyDir` volumes at `/inputs`, `/outputs`, and `/workspace`. It SHALL mount the `octoba-git` Secret when the config lists repos. It SHALL mount the OpenCode Secret key when `openCodeSecret` is set.

A trigger WorkflowTemplate SHALL accept the source stream, epoch, sequence, subject, namespace, and workflow name as parameters, and SHALL pass the retry number. A schedule WorkflowTemplate SHALL accept the namespace and workflow name as parameters, SHALL pass the retry number, and SHALL use `{{workflow.name}}` as its run name. See [Schedule](schedule.md#requirement-cronworkflow-resource).

The work ConfigMap SHALL hold the command, args, effective model, repos, Git user identity, outputs, dead-letter settings, the input schema reference, and the schema documents named by the workflow input and outputs. For a schedule it SHALL also hold the cron expression. When the spec omits `git.user.name` or `git.user.email`, the controller SHALL use `ralph-zon[bot]` or `ralph-zon[bot]@users.noreply.github.com`. It MUST NOT hold Secret data. It MUST NOT hold a schema document the workflow does not name. See [Schema Distribution](schema.md#requirement-schema-distribution).

The CronWorkflow SHALL reference the schedule's WorkflowTemplate and hold the schedule fields. See [Schedule](schedule.md#requirement-cronworkflow-resource).

The controller SHALL set an ownerReference to the `OctobaConfig` on each generated resource and on the OpenCode Secret. It SHALL add the standard labels and the repository annotation. It SHALL adopt a resource only when the labels and annotation match.

The controller SHALL maintain the `webhook-routes` ConfigMap in the Octoba namespace as described in [Webhook Routes](#requirement-webhook-routes).

The controller SHALL delete generated resources that the spec no longer produces. The WorkflowTemplate SHALL set the TTL, mutex, and dead-letter retry settings from the spec.

#### Scenario: Trigger templates are rendered

- GIVEN a config with one prompt trigger
- WHEN the controller reconciles
- THEN one WorkflowTemplate and one work ConfigMap exist in the config namespace
- AND the template runs `octoba work`
- AND it mounts the work ConfigMap and the `octoba-nats` Secret

#### Scenario: Schedule resources are rendered

- GIVEN a config with one schedule
- WHEN the controller reconciles
- THEN one WorkflowTemplate, one work ConfigMap, and one CronWorkflow exist in the config namespace
- AND the work ConfigMap holds the cron expression
- AND the CronWorkflow references the template

#### Scenario: OpenCode mount is optional

- GIVEN a config without `openCodeSecret`
- WHEN the controller reconciles
- THEN the template does not mount an OpenCode Secret

#### Scenario: Only named schemas are mounted

- GIVEN a config with two schemas and a trigger that names one
- WHEN the controller renders the trigger work ConfigMap
- THEN the ConfigMap holds the named document
- AND it does not hold the unused document

#### Scenario: Work ConfigMap holds the Git identity

- GIVEN an `OctobaConfig` with `git.user.name` and `git.user.email`
- WHEN the controller renders a work ConfigMap
- THEN it holds the configured name and email

#### Scenario: Work ConfigMap holds the effective model

- GIVEN a root model and a workflow with its own model
- WHEN the controller renders the trigger work ConfigMaps
- THEN the workflow without its own model holds the root model
- AND the workflow with its own model holds the workflow model

#### Scenario: Generated resources are owned

- GIVEN a reconciled config
- WHEN a generated WorkflowTemplate or CronWorkflow is read
- THEN it carries an ownerReference to the `OctobaConfig`
- AND it carries the managed-by, part-of, and instance labels
- AND it carries the repository annotation

#### Scenario: Removed workflow is pruned

- GIVEN a config with two workflows and both are applied
- WHEN the config removes one workflow
- THEN the controller deletes its WorkflowTemplate and work ConfigMap
- AND it deletes its CronWorkflow when it was a schedule
- AND the other workflow stays

#### Scenario: Resource size is checked

- GIVEN a rendered work ConfigMap, including its schema documents, larger than the Kubernetes limit
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Invalid`

### Requirement: Stream Subjects

The controller SHALL add these subjects to the [cluster config stream](cluster-config.md#requirement-nats-stream):

* Every trigger subject pattern
* Every trigger output subject
* Every trigger dead-letter subject
* Every schedule output subject
* Every schedule dead-letter subject
* Every webhook subject

It MUST NOT remove a subject. It SHALL add only missing subjects. It SHALL hold the stream lease while it reads and updates the stream. It SHALL set `Ready=False` with `reason: StreamRejectedSubject` when the stream rejects a subject or pattern.

#### Scenario: Subjects are added once

- GIVEN a stream without `orders.created`, `orders.done`, and `orders.failed`
- AND a workflow with those input, output, and dead-letter subjects
- WHEN the controller reconciles
- THEN the stream holds all three
- AND a second reconcile adds none

#### Scenario: Webhook subject is added

- GIVEN a config with webhook subject `github.zon/octoba.pr-comment`
- WHEN the controller reconciles
- THEN the stream holds `github.zon/octoba.pr-comment`

#### Scenario: Schedule subjects are added

- GIVEN a config with a schedule whose output and dead-letter subjects are missing
- WHEN the controller reconciles
- THEN the stream holds both subjects
- AND it adds no trigger pattern for the schedule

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

The controller SHALL record an activation sequence for each trigger subject pattern when it first applies the pattern. The sequence SHALL be `stream.State.LastSeq + 1` at that time. A schedule has no subject pattern and gets no activation sequence.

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

The controller SHALL validate the `webhooks` list in every `OctobaConfig`. It SHALL add every webhook subject to the stream under the [stream lease](cluster-config.md#requirement-nats-stream). It SHALL add the exact webhook subject and MUST NOT add a wildcard for an empty `events` list.

It MUST NOT require a CLI command to add the subjects. It SHALL retry on the next event or resync. It SHALL record failures in logs and metrics.

#### Scenario: Webhook subjects are added

- GIVEN an `OctobaConfig` with webhook subject `github.zon/octoba.pr-comment`
- WHEN the controller reconciles it
- THEN the stream holds `github.zon/octoba.pr-comment`

#### Scenario: Empty events adds no wildcard

- GIVEN a webhook with an empty `events` list and subject `github.zon/octoba.pr-comment`
- WHEN the controller reconciles it
- THEN the stream holds `github.zon/octoba.pr-comment`
- AND it holds no wildcard subject for the webhook

#### Scenario: Removed webhook subject stays

- GIVEN a reconciled config whose webhook subject is in the stream
- WHEN the config removes the webhook
- THEN the stream still holds the subject

#### Scenario: No command is needed

- GIVEN an installed chart with webhooks enabled
- AND an applied repository config with a webhook
- WHEN the user does not run any command
- THEN the controller adds the webhook subject

### Requirement: Webhook Routes

The controller SHALL write the routes for every valid config to the `webhook-routes` ConfigMap in the Octoba namespace under the `routes.yaml` key. A route SHALL hold the normalized repository URI from the config's `octoba.io/repo` annotation and the config's webhook list. Octoba SHALL normalize the URI as [Webhooks Config](webhooks-config.md#requirement-repo-uri) describes.

The controller SHALL replace a config's route when its webhook list changes and SHALL remove the route when the list becomes empty. It SHALL remove the config's route when the user deletes the config. A failed config SHALL keep its last good route. It SHALL retry on the next event or resync. It SHALL record failures in logs and metrics.

#### Scenario: Route is written

- GIVEN a valid `OctobaConfig` for `github.com/zon/octoba` with one webhook
- WHEN the controller reconciles it
- THEN the Octoba namespace holds the `webhook-routes` ConfigMap
- AND its `routes.yaml` key holds a route for `github.com/zon/octoba` with the webhook

#### Scenario: Several routes are written

- GIVEN valid configs for two repositories with webhooks
- WHEN the controller reconciles them
- THEN `routes.yaml` holds a route for each repository

#### Scenario: Route URI is normalized

- GIVEN a config whose `octoba.io/repo` annotation holds `https://GitHub.com/Zon/Octoba.git/`
- WHEN the controller writes its route
- THEN the route URI is `github.com/zon/octoba`

#### Scenario: Webhook change replaces the route

- GIVEN a reconciled config with one webhook
- WHEN the config changes its webhook list
- THEN the route holds the new webhook list

#### Scenario: Removed webhooks remove the route

- GIVEN a reconciled config with a route
- WHEN the config removes its last webhook
- THEN the route is removed

#### Scenario: Config deletion removes the route

- GIVEN a reconciled config with a route
- AND a route for another config
- WHEN the user deletes the config
- THEN its route is removed
- AND the other route stays

#### Scenario: Failed config keeps its route

- GIVEN a reconciled config with a route
- WHEN its spec becomes invalid
- THEN it sets `Ready=False` with `reason: Invalid`
- AND its route stays unchanged

#### Scenario: Route write failure is reported

- GIVEN the API rejects an update to the `webhook-routes` ConfigMap
- WHEN the controller reconciles a config with webhooks
- THEN it sets `Ready=False` with `reason: Error`
- AND it keeps the last good routes
- AND it retries on the next event or resync

### Requirement: Lifecycle

A finalizer SHALL stop dispatch and delete the consumer before the resource leaves the cluster.

Kubernetes garbage collection SHALL delete the generated resources when the user deletes the `OctobaConfig`. Argo SHALL delete the Workflows a deleted CronWorkflow started.

The controller SHALL remove the config's route from the `webhook-routes` ConfigMap when the user deletes the config. It MUST NOT remove stream subjects, the `octoba-git` Secret, or chart resources when it deletes a config.

#### Scenario: Delete removes the consumer

- GIVEN a reconciled config
- WHEN the user deletes the `OctobaConfig`
- THEN the finalizer deletes the consumer
- AND the generated resources are removed

#### Scenario: Delete removes schedule runs

- GIVEN a reconciled schedule that has started a run
- WHEN the user deletes the `OctobaConfig`
- THEN Kubernetes removes the CronWorkflow
- AND Argo removes the Workflows the CronWorkflow started

#### Scenario: Delete keeps shared resources

- GIVEN a reconciled config
- WHEN the user deletes the `OctobaConfig`
- THEN the stream subjects stay

#### Scenario: Delete removes the webhook route

- GIVEN a reconciled config with a webhook route
- WHEN the user deletes the `OctobaConfig`
- THEN the `webhook-routes` ConfigMap no longer holds the config's route
- AND the `octoba-git` Secret stays
- AND the chart resources stay
