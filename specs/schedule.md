# Schedule Specification

## Purpose

Run a workflow on a cron schedule. The controller owns one Argo `CronWorkflow` per schedule, and `octoba work` runs the scheduled command without a source message. See [Schedule Design](../docs/design/experience/schedule.md), [Config](config.md#requirement-schedule-definition), and [Work](work.md).

## Requirements

### Requirement: CronWorkflow Resource

The controller SHALL create one Argo `CronWorkflow` for each entry in `OctobaConfig.spec.schedule`.

The CronWorkflow SHALL hold:

| Field | Value |
|---|---|
| `metadata.name` | The schedule name, at most 52 characters |
| `metadata.namespace` | The config namespace |
| `metadata.labels` | The standard Octoba labels, including `app.kubernetes.io/component: schedule` |
| `metadata.annotations` | The repository annotation |
| `metadata.ownerReferences` | The `OctobaConfig` |
| `spec.schedules` | The cron expression without its timezone prefix |
| `spec.timezone` | The timezone prefix, or `UTC` |
| `spec.concurrencyPolicy` | `Forbid` |
| `spec.workflowSpec.workflowTemplateRef.name` | The schedule workflow name |
| `spec.workflowSpec.arguments.parameters` | `namespace` and `name` |

`namespace` SHALL hold the config namespace. `name` SHALL hold the schedule workflow name.

Octoba SHALL set `spec.schedules` and `spec.timezone`. The `spec.schedules` field SHALL require Argo Workflows 3.6 or later. See [Argo Workflows CronWorkflows](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/).

`concurrencyPolicy: Forbid` SHALL skip a run while the previous run is active. A workflow `mutex` SHALL still serialize the run against other workflows. `startingDeadlineSeconds` SHALL stay at Argo's default, so a run missed while the controller is down is not caught up.

Argo's successful and failed history limits SHALL stay at their defaults. The workflow `ttl` SHALL also apply to each run.

The schedule's WorkflowTemplate SHALL pass `{{workflow.name}}` as the run name. Argo SHALL add a timestamp suffix, so every run has a unique name.

#### Scenario: CronWorkflow fields

- GIVEN a schedule named `weekday-report` with cron `0 9 * * 1-5`
- WHEN the controller reconciles the config
- THEN the CronWorkflow uses that name, cron, and `UTC` timezone
- AND it references the `weekday-report` WorkflowTemplate
- AND it passes the config namespace and `weekday-report`

#### Scenario: CronWorkflow uses the schedule timezone

- GIVEN a schedule with cron `TZ=America/New_York 0 9 * * *`
- WHEN the controller reconciles the config
- THEN `spec.timezone` is `America/New_York`
- AND `spec.schedules` holds `0 9 * * *`

#### Scenario: Active run forbids overlap

- GIVEN a schedule whose previous run is still active
- WHEN the next cron time arrives
- THEN Argo skips the new run

#### Scenario: Mutex still serializes runs

- GIVEN a schedule with a mutex held by another workflow
- WHEN the schedule fires
- THEN the run waits for the mutex

#### Scenario: Each run has a unique name

- GIVEN a schedule that has run twice
- WHEN both runs are read
- THEN each run name starts with the schedule and ends with a unique suffix

#### Scenario: Missed run is not caught up

- GIVEN the controller is down when a schedule fires
- WHEN the controller returns after `startingDeadlineSeconds`
- THEN Argo does not start the missed run

### Requirement: Schedule Reconcile

The controller SHALL validate each schedule cron expression as [Argo Workflows](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/) does and validate the schedule fields. It SHALL check that the `CronWorkflow` CRD exists when the spec holds a schedule.

The controller SHALL create, update, or delete CronWorkflows to match the spec. It SHALL set `Ready=False` with `reason: NameConflict` when a generated name belongs to another config.

When a CronWorkflow write fails, the controller SHALL set `Ready=False` with `reason: Error`. It SHALL retry on the next event or resync.

The controller SHALL recreate a CronWorkflow that someone deletes outside Octoba on the next reconcile or resync. It MUST NOT watch CronWorkflows.

#### Scenario: Schedule is created

- GIVEN a config with a new schedule
- WHEN the controller reconciles
- THEN the CronWorkflow exists

#### Scenario: Schedule change is updated

- GIVEN a reconciled schedule
- WHEN its cron expression changes
- THEN the controller updates the CronWorkflow

#### Scenario: Removed schedule is deleted

- GIVEN a reconciled schedule
- WHEN the config removes the schedule
- THEN the controller deletes its CronWorkflow

#### Scenario: Name conflict is reported

- GIVEN a CronWorkflow name owned by another config
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: NameConflict`
- AND it leaves the existing CronWorkflow unchanged

#### Scenario: Missing CronWorkflow CRD

- GIVEN a cluster without the `CronWorkflow` CRD
- AND a config with a schedule
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Invalid`
- AND it creates no CronWorkflow

#### Scenario: Write failure is retried

- GIVEN a CronWorkflow write that fails
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Error`
- AND it retries on the next event or resync

#### Scenario: External deletion is repaired

- GIVEN a reconciled schedule
- WHEN someone deletes its CronWorkflow
- THEN the controller recreates it on the next reconcile or resync

### Requirement: Schedule Work Step

The schedule's WorkflowTemplate SHALL run one `octoba work` step.

It SHALL pass the run name, target namespace, workflow name, and retry number. It SHALL use `{{workflow.name}}` as the run name.

The work ConfigMap SHALL hold the cron expression. The cron expression SHALL select schedule mode.

In schedule mode, `octoba work` SHALL connect to NATS for outputs and dead letters. It MUST NOT fetch a source message, write `/inputs/body.json` or `/inputs/headers.json`, check an input schema, or resolve input mapping.

The command SHALL run with the repository and runner behavior in [Work](work.md#requirement-repository-cloning) and [Work](work.md#requirement-command-execution).

#### Scenario: Schedule mode is selected

- GIVEN a work ConfigMap with a cron expression
- WHEN `octoba work` starts
- THEN it runs in schedule mode

#### Scenario: No source message is fetched

- GIVEN a schedule run
- WHEN `octoba work` starts
- THEN it does not fetch a stream message
- AND it writes no input files

#### Scenario: Run inputs are passed

- GIVEN a schedule run named `weekday-report-4k2p9`
- WHEN the step starts
- THEN `octoba work` receives that run name, the namespace, the workflow name, and the retry number

#### Scenario: No input mapping is resolved

- GIVEN a schedule workflow whose command contains no input mapping
- WHEN the command runs
- THEN `octoba work` does not resolve subject, header, or body values

#### Scenario: No input schema is checked

- GIVEN a schedule workflow
- WHEN the command runs
- THEN `octoba work` does not check an input schema

### Requirement: Schedule Outputs

After the command succeeds, `octoba work` SHALL read and publish each output with the rules in [Work Outputs](work.md#requirement-output-publishing). It SHALL check each named output schema before publishing.

`Nats-Msg-Id` SHALL be deterministic from the run name, target namespace, workflow name, and output subject. A retry within the duplicate window MUST NOT publish a second message for the same output in one run. A later run SHALL publish again.

#### Scenario: Schedule output is published

- GIVEN a successful schedule command that writes an output file
- WHEN `octoba work` publishes it
- THEN the stream holds the output on its subject

#### Scenario: Schedule output schema mismatch

- GIVEN a schedule output with a schema
- AND an output file that does not match it
- WHEN `octoba work` publishes it
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Retry does not publish twice

- GIVEN an output already published for a run
- WHEN the step runs again within the duplicate window
- THEN the stream holds one message for that output

#### Scenario: Later run publishes again

- GIVEN a schedule that published an output on one run
- WHEN the next run publishes the same output subject
- THEN the stream holds a new message for the later run

### Requirement: Schedule Dead Letter

A schedule SHALL have only the work failure phase. It MUST NOT have a dispatch phase.

The work ConfigMap SHALL hold the schedule's dead letter and attempt limit. A schedule without a dead letter SHALL run one attempt.

After a failure, `octoba work` SHALL publish the schedule dead letter only on the last attempt. Every attempt SHALL exit with code 1 so Argo retries the earlier attempts. A dead-letter publish failure SHALL fail the step.

The dead letter SHALL carry a `failure` object with `phase` set to `work`, the workflow name, namespace, failed attempt starting at 1, failure text, failure time, `schedule` set to the cron expression, and `run` set to the Argo Workflow name. It MUST NOT carry a `message` object.

It SHALL carry `Octoba-Phase`, `Octoba-Workflow`, `Octoba-Namespace`, `Octoba-Attempt`, `Octoba-Error`, `Octoba-Time`, `Octoba-Schedule`, and `Octoba-Run` headers. It MUST NOT carry stream, epoch, sequence, or subject headers.

`Nats-Msg-Id` SHALL be deterministic from the run name, target namespace, workflow name, and phase. A retry within the duplicate window MUST NOT publish a second dead letter. See [Dead Letter Design](../docs/design/experience/dead-letter.md#schedule).

A schedule step MUST NOT exit with code 3.

#### Scenario: Only the last attempt dead-letters

- GIVEN a schedule with a dead letter and an attempt limit of 3
- WHEN the command fails on attempts 1, 2, and 3
- THEN attempts 1 and 2 publish no dead letter
- AND attempt 3 publishes one dead letter
- AND every attempt exits with code 1

#### Scenario: Schedule dead letter contents

- GIVEN a failed schedule command on attempt 2 of 2
- WHEN `octoba work` publishes the dead letter
- THEN its phase is `work`
- AND its schedule holds the cron expression
- AND its run holds the Argo Workflow name
- AND it has no message object

#### Scenario: Schedule dead letter headers

- GIVEN a schedule dead letter
- WHEN its headers are read
- THEN it holds `Octoba-Schedule` and `Octoba-Run`
- AND it holds no stream, epoch, sequence, or subject header

#### Scenario: Dead-letter retry does not publish twice

- GIVEN a schedule dead letter already published for a run
- WHEN `octoba work` retries within the duplicate window
- THEN the stream holds one dead letter for that run

#### Scenario: Schedule step never exits with code 3

- GIVEN any schedule step failure
- WHEN `octoba work` exits
- THEN it exits with code 1
- AND it does not exit with code 3

### Requirement: Schedule Lifecycle

Removing a schedule entry SHALL make the controller delete its CronWorkflow. Kubernetes garbage collection SHALL remove the CronWorkflows when the `OctobaConfig` is deleted. Argo SHALL remove the Workflows those CronWorkflows started.

Workflows started by triggers SHALL stay.

#### Scenario: Removing an entry removes its runs

- GIVEN a reconciled schedule that has started runs
- WHEN the config removes the schedule
- THEN the controller deletes the CronWorkflow
- AND Argo removes the Workflows it started

#### Scenario: Deleting the config keeps trigger runs

- GIVEN a reconciled config with a trigger and a schedule
- AND a Workflow from each
- WHEN the user deletes the `OctobaConfig`
- THEN the schedule and its runs are removed
- AND the trigger Workflow stays
