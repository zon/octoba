# Message Dispatch Specification

## Purpose

Consume the stream and create Argo Workflows for each trigger in an [`OctobaConfig`](octoba-config.md). The controller owns one durable consumer per config that has triggers and records its state in `status`. Schedules start workflows without the consumer. See [Consumers Design](../docs/design/experience/consumers.md), [Controller Design](../docs/design/experience/controller.md), and [Schedule](schedule.md).

## Requirements

### Requirement: Controller Service

`octoba controller` SHALL run the cluster-wide controller and dispatch service. It SHALL watch `OctobaConfig` resources across every namespace and process only those in a `repoNamespaces` entry. It SHALL watch the `cluster` ConfigMap.

It SHALL reconcile on startup, on every watch event, on NATS reconnect, and on a periodic interval. See [NATS Connection](nats-connection.md) for startup and reconnect behavior.

When the `cluster` ConfigMap changes, it SHALL apply the new `repoNamespaces` and limits without a restart. A malformed `cluster` ConfigMap SHALL keep the last good config and retry on the next event or resync.

A failing config SHALL set `Ready=False` on that resource. It MUST NOT stop other configs or their dispatch.

#### Scenario: Configs are reconciled on startup

- GIVEN two applied `OctobaConfig` resources
- WHEN the controller starts
- THEN it reconciles both
- AND it creates their consumers

#### Scenario: Namespace joins the list without a restart

- GIVEN a running controller
- AND an `OctobaConfig` in a namespace outside `repoNamespaces`
- WHEN `repoNamespaces` adds the namespace
- THEN the controller reconciles the config
- AND it starts dispatch
- AND it did not restart

#### Scenario: Namespace leaves the list

- GIVEN a reconciled `OctobaConfig` in a namespace in `repoNamespaces`
- WHEN `repoNamespaces` removes the namespace
- THEN dispatch for the config stops
- AND the controller sets `Ready=False` with `reason: NamespaceNotAllowed`

#### Scenario: Config outside the list is ignored

- GIVEN an `OctobaConfig` in a namespace outside `repoNamespaces`
- WHEN the controller watches it
- THEN it does not reconcile it
- AND it writes no status
- AND it creates no consumer

#### Scenario: Cluster config change re-renders

- GIVEN a reconciled `OctobaConfig`
- WHEN `limits` in the `cluster` ConfigMap changes
- THEN the controller reconciles the config with the new limits
- AND the rendered WorkflowTemplates, work ConfigMaps, and CronWorkflows hold the new limits

#### Scenario: Malformed cluster config is ignored

- GIVEN a running controller
- WHEN the `cluster` ConfigMap becomes invalid
- THEN the controller keeps the last good config
- AND its configs keep dispatching

#### Scenario: One config fails alone

- GIVEN two configs where one has an invalid Secret
- WHEN the controller reconciles
- THEN the invalid config reports `Ready=False`
- AND the other config keeps dispatching

#### Scenario: Reconnect resyncs consumers

- GIVEN a running controller and a lost NATS connection
- WHEN the connection returns
- THEN it reconciles every config

See [Reconnect](nats-connection.md#requirement-reconnect).

#### Scenario: Missing setting stops startup

- GIVEN a controller without a NATS URL, stream, or credential
- WHEN `octoba controller` starts
- THEN it exits non-zero

### Requirement: Controller Deployment

The chart SHALL create one controller Deployment in the Octoba namespace. It SHALL run one replica with the `Recreate` strategy. Two active replicas would race on consumers and stream updates.

The Deployment SHALL run `octoba controller` with the image values. It SHALL render the connection and limits into its environment and mount the source NATS Secret at `/etc/octoba/nats`.

#### Scenario: Deployment runs the controller

- GIVEN a valid chart install
- WHEN the Deployment is read
- THEN it runs one replica with the `Recreate` strategy
- AND it runs `octoba controller`
- AND the source Secret is mounted at `/etc/octoba/nats`

### Requirement: Consumer Ownership

The controller SHALL create one durable consumer for each `OctobaConfig` that has triggers. A schedule-only config has no consumer. The name SHALL be `octoba-<hash>`, where the hash uses the repository identifier. The name SHALL use only characters NATS allows in a durable name. The description SHALL hold the repository host and path.

The controller SHALL reconcile configs, consumers, and status on startup, reconnect, and a periodic interval. It SHALL create missing consumers, replace changed consumers, and delete consumers with no config.

#### Scenario: One consumer per config with triggers

- GIVEN two reconciled configs with triggers
- WHEN the stream is read
- THEN it holds one consumer for each config

#### Scenario: Consumer deletion

- GIVEN a consumer with no `OctobaConfig`
- WHEN the controller reconciles
- THEN it deletes the consumer

### Requirement: Consumer Filters

The consumer filter list SHALL hold the subject patterns of the triggers in the config. Each pattern SHALL appear once. When one pattern covers another, the list MUST keep only the broader pattern. A pattern covers another when every subject that matches the other also matches it. Partly overlapping patterns SHALL both stay.

A schedule MUST NOT add a filter. Only triggers use the consumer.

The controller MUST still match each trigger's own patterns locally, so one filter may select a message for several triggers. A dead-letter subject that triggers no workflow is not a filter. Two configs that use the same pattern SHALL each receive the message.

The controller SHALL delete the consumer when the config has no trigger patterns.

#### Scenario: Broader pattern replaces a covered pattern

- GIVEN patterns `orders.*` and `orders.created`
- WHEN the filter list is built
- THEN it holds only `orders.*`

#### Scenario: Partial overlap keeps both patterns

- GIVEN patterns `orders.*` and `*.created`
- WHEN the filter list is built
- THEN both stay

#### Scenario: Dead-letter subject is not a filter

- GIVEN a workflow with subject `orders.created` and dead letter `orders.failed`
- AND no workflow uses `orders.failed` as a subject
- WHEN the filter list is built
- THEN it holds only `orders.created`

#### Scenario: No patterns deletes the consumer

- GIVEN a config with no trigger patterns
- WHEN the controller reconciles
- THEN it deletes the consumer

#### Scenario: Schedule-only config has no consumer

- GIVEN a config with schedules and no triggers
- WHEN the controller reconciles
- THEN it creates no consumer

#### Scenario: Adding a schedule keeps the consumer

- GIVEN a reconciled config with one trigger
- WHEN the config adds a schedule
- THEN the consumer keeps its filters
- AND the controller does not replace it

#### Scenario: Shared pattern feeds both configs

- GIVEN two configs with the same subject pattern
- WHEN a matching message arrives
- THEN both configs create their own workflows

### Requirement: Consumer State

The controller SHALL record the consumer state in `OctobaConfig.status`:

* `epoch` — the stream creation time the consumer was built against
* `resume` — the next stream sequence
* `consumer` — the durable consumer name
* `patterns` — each trigger's patterns with their activation sequences

Only the controller SHALL write `status`.

#### Scenario: State contents

- GIVEN a reconciled config with two patterns
- WHEN status is read
- THEN it holds the epoch, resume, consumer name, and both patterns with their sequences

#### Scenario: State ownership

- GIVEN an applied config
- WHEN status is read
- THEN `octoba apply` did not write it

### Requirement: Consumer Change and Replacement

A consumer-relevant change is a change to the set of trigger names, a trigger subject pattern, a pattern activation sequence, or the stream epoch. A schedule change is not consumer-relevant.

The controller SHALL replace the consumer on a consumer-relevant change. It SHALL delete the old consumer and create a new one that filters only on the new patterns. It MUST NOT keep the old filters. It SHALL reload other changes in place.

When it replaces a consumer, it SHALL:

1. Stop pulling
2. Check each new filter against the stream subjects
3. Compute the start sequence
4. Write `status` with the new epoch, `resume` set to the start sequence, and the new trigger set
5. Delete the old consumer
6. Create the new consumer at the start sequence with the new filters
7. Resume pulling

When a filter is invalid, it MUST keep the old consumer and set `Ready=False` with `reason: StreamRejectedSubject`.

#### Scenario: Replacement follows the status write order

- GIVEN a changed pattern
- WHEN the controller replaces the consumer
- THEN it writes the start sequence to status before it deletes the old consumer

#### Scenario: Invalid filter keeps the old consumer

- GIVEN a new filter that the stream rejects
- WHEN the controller reconciles
- THEN it keeps the old consumer
- AND it sets `Ready=False`

#### Scenario: Crash after the status write

- GIVEN a crash after writing the new `resume`
- WHEN the controller restarts
- THEN it creates the consumer at `resume`

#### Scenario: Crash before the status write

- GIVEN a crash before writing the new `resume`
- WHEN the controller restarts
- THEN it computes the start sequence again

#### Scenario: Replacement resets delivery count

- GIVEN a message delivered several times
- WHEN the controller replaces the consumer
- THEN the delivery count resets

#### Scenario: Other changes reload in place

- GIVEN a change only to a trigger target namespace or dead-letter subject
- WHEN the controller reconciles
- THEN it keeps the consumer
- AND it reloads the config in place

#### Scenario: Schedule change keeps the consumer

- GIVEN a reconciled config with a trigger and a schedule
- WHEN only the schedule changes
- THEN the controller keeps the consumer
- AND it reloads the schedule in place

### Requirement: Start Position

The start sequence SHALL be the lower of:

* The old consumer's next unprocessed sequence, `AckFloor.Stream + 1`. When the consumer has no ack, use its `OptStartSeq`
* The earliest activation sequence among the added or changed patterns

When no pattern has a new or changed activation sequence, the start sequence SHALL be the old position. The start sequence MUST be at least 1.

A message SHALL trigger a workflow only when it matches a trigger pattern whose activation sequence is at or before the message sequence.

#### Scenario: Unchanged patterns keep their backlog

- GIVEN an old position of 100 and no changed pattern
- WHEN the controller creates the consumer
- THEN it starts at 100

#### Scenario: Changed pattern starts at its activation

- GIVEN an old position of 100 and a changed pattern activation of 40
- WHEN the controller creates the consumer
- THEN it starts at 40

#### Scenario: Start sequence is at least one

- GIVEN an old position of 0
- WHEN the controller computes the start sequence
- THEN it is 1

#### Scenario: Activation gates old messages

- GIVEN a pattern with activation sequence 100
- WHEN a message at sequence 99 matches
- THEN it does not trigger the workflow
- AND a message at sequence 100 triggers it

### Requirement: Startup Reconciliation

The controller SHALL check status, the spec, and the consumer on startup:

* The epoch differs. It SHALL treat every pattern as new, replace the consumer, and record the new epoch
* The consumer exists and status matches the spec. It SHALL attach at the saved position
* The consumer exists and status differs. It SHALL replace the consumer
* The consumer is missing and status matches. It SHALL create it at `resume`
* The consumer is missing and status differs. It SHALL use `resume` as the old position, write status, and create it at the start sequence
* Status is missing. It SHALL treat every pattern as new, write status, and replace the consumer

A restart with no change SHALL attach to the existing consumer and MUST NOT replay messages.

#### Scenario: Status epoch differs

- GIVEN a status epoch from an older stream
- WHEN the controller starts
- THEN it replaces the consumer against the new epoch

#### Scenario: Consumer and status match

- GIVEN a matching consumer and status
- WHEN the controller starts
- THEN it attaches and does not replay

#### Scenario: Consumer filters differ

- GIVEN a consumer whose filters differ from the spec
- WHEN the controller starts
- THEN it replaces the consumer

#### Scenario: Consumer is missing

- GIVEN a missing consumer and matching status
- WHEN the controller starts
- THEN it creates the consumer at `resume`

#### Scenario: Status is missing

- GIVEN a config without status
- WHEN the controller starts
- THEN it treats every pattern as new
- AND it creates a new consumer

### Requirement: Stream Epoch Mismatch

The controller SHALL compare the live stream creation time with `status.epoch` on each reconcile. When they differ, it SHALL reset every activation sequence to the next stream sequence and replace the consumer.

It MUST NOT wait for `octoba apply` to recover from a recreated stream.

#### Scenario: Recreated stream resets the consumer

- GIVEN a config with an old epoch
- WHEN the stream is recreated
- THEN the controller records the new epoch
- AND it replaces the consumer

#### Scenario: Dispatch resumes after recreation

- GIVEN a stopped consumer after a stream recreation
- WHEN the controller reconciles
- THEN it replaces the consumer and resumes dispatch

### Requirement: Delete and Cleanup

A finalizer SHALL stop dispatch and delete the consumer before the `OctobaConfig` leaves the cluster. The controller SHALL also delete consumers with no config on startup after the config list syncs.

A re-applied config SHALL start its patterns at new activation sequences. The controller MUST NOT process messages published while the config was absent.

#### Scenario: Config deletion removes the consumer

- GIVEN a reconciled config
- WHEN the user deletes the `OctobaConfig`
- THEN the finalizer deletes the consumer

#### Scenario: Startup removes orphans

- GIVEN a consumer with no config
- WHEN the controller starts
- THEN it deletes the consumer

#### Scenario: Reapply skips absent-period messages

- GIVEN a config that was absent while messages were published
- WHEN the user applies it again
- THEN old messages do not trigger workflows

### Requirement: Consumer Settings

The controller SHALL use a pull consumer with explicit acknowledgment. `AckWait` SHALL be longer than the longest dispatch attempt. `MaxDeliver` SHALL be `-1`. `MaxAckPending` SHALL be 1 for each consumer. A retryable create failure SHALL use `NakWithDelay` with a bounded backoff.

The controller SHALL process one message at a time for each consumer.

#### Scenario: Consumer settings

- GIVEN a reconciled config
- WHEN the consumer is read
- THEN it is a pull consumer with explicit acknowledgment
- AND its `AckWait`, `MaxDeliver`, and `MaxAckPending` match the rules

#### Scenario: Stream order is kept

- GIVEN two messages in stream order
- WHEN the controller dispatches
- THEN it handles the first before the second

### Requirement: Workflow Dispatch

The controller SHALL process only the triggers in the config that owns the consumer. A schedule MUST NOT receive a dispatched message. For each trigger whose pattern matches the message subject and whose activation sequence is at or before the message sequence, it SHALL create one Workflow in the workflow namespace. It MUST NOT copy the message body or resolve input mapping.

A Workflow SHALL run the workflow's WorkflowTemplate. It SHALL pass the stream name, stream epoch, message sequence, source subject, target namespace, and configured workflow name as parameters.

The Workflow name SHALL be derived from the configured workflow name, stream name, stream epoch, and message sequence. It SHALL truncate the configured name and append a short hash of those values, so the name is at most 63 characters.

A message delivered again MUST find the existing Workflow and count it as created. When the Workflow TTL has deleted it, a later delivery SHALL create a new one.

#### Scenario: One Workflow per matching trigger

- GIVEN a message that matches two triggers
- WHEN the controller dispatches
- THEN it creates two Workflows

#### Scenario: Non-matching triggers are ignored

- GIVEN a message that matches no trigger
- WHEN the controller dispatches
- THEN it creates no Workflow
- AND it acknowledges the message

#### Scenario: Schedules are not dispatched

- GIVEN a config with a schedule and no trigger that matches the message
- WHEN the controller dispatches
- THEN it creates no Workflow for the schedule

#### Scenario: Workflow parameters

- GIVEN a matching message
- WHEN the Workflow is created
- THEN it passes the stream, epoch, sequence, subject, namespace, and workflow name to the template

#### Scenario: Redelivery is idempotent

- GIVEN a Workflow that already exists
- WHEN the message is delivered again
- THEN the controller creates no second Workflow
- AND it counts the workflow as created

#### Scenario: Deleted Workflow is recreated

- GIVEN a Workflow deleted by its TTL
- WHEN the message is delivered again
- THEN the controller creates a new Workflow

#### Scenario: Workflow name length

- GIVEN a long configured workflow name
- WHEN the Workflow is created
- THEN its name is at most 63 characters

### Requirement: Dispatch Retry and Abandon

The controller SHALL retry a message until `limits.dispatchAttempts` run out or the dispatch deadline passes. It SHALL measure the deadline from the source message timestamp. A restart MUST NOT reset the delivery count or the deadline.

A workflow becomes resolved when its Workflow exists, when the controller publishes its dead letter, or when the controller abandons it.

Once the attempts run out or the deadline passes, the controller SHALL stop creating Workflows. It SHALL publish a dead letter for each unresolved workflow that has one. It SHALL record an abandoned workflow for each unresolved workflow without one. It SHALL increment `octoba_dispatch_abandoned_total` with the workflow name.

It SHALL acknowledge the message once every matching workflow resolves.

#### Scenario: A retry creates the Workflow

- GIVEN a create failure
- WHEN the controller retries and the create succeeds
- THEN it acknowledges the message

#### Scenario: Attempts run out with a dead letter

- GIVEN a workflow with a dead letter and exhausted attempts
- WHEN the controller stops
- THEN it publishes the dead letter
- AND it acknowledges the message

#### Scenario: Attempts run out without a dead letter

- GIVEN a workflow without a dead letter and exhausted attempts
- WHEN the controller stops
- THEN it records the abandoned workflow
- AND it acknowledges the message

#### Scenario: Timeout stops dispatch

- GIVEN a message older than `limits.dispatchTimeout`
- WHEN the controller dispatches
- THEN it stops retrying
- AND it resolves each workflow

#### Scenario: Restart keeps the delivery count

- GIVEN a message with two failed deliveries
- WHEN the controller restarts
- THEN the next delivery is the third attempt

### Requirement: Dispatch Dead Letters

The controller SHALL publish a dead letter when a trigger workflow cannot be created. A schedule has no dispatch phase and no dispatch dead letter. The envelope and headers SHALL follow the [Dead Letter](../docs/design/experience/dead-letter.md) contract with phase `dispatch`.

It SHALL set `Nats-Msg-Id` from the source stream, stream epoch, sequence, target namespace, workflow name, and phase.

When the publish fails, it MUST NOT acknowledge the message. At the dispatch deadline, it SHALL acknowledge the message and increment `octoba_dead_letter_failed_total` with the workflow name. The stream SHALL keep the source message.

#### Scenario: Dispatch dead letter contents

- GIVEN an exhausted dispatch for a matching message
- WHEN the dead letter is published
- THEN it holds the failure and source message
- AND its phase is `dispatch`

#### Scenario: Header-only failure

- GIVEN a source message whose body is not JSON, or an envelope too large for the payload limit
- WHEN the controller publishes the dead letter
- THEN it publishes headers only

#### Scenario: Duplicate dead letter

- GIVEN a dead letter already published
- WHEN the controller retries within the duplicate window
- THEN the stream stores only one dead letter

#### Scenario: Failed dead-letter publish

- GIVEN a dead-letter publish that fails
- WHEN the controller retries
- THEN it does not acknowledge the message

#### Scenario: Timeout acknowledges a failed publish

- GIVEN a dead-letter publish that keeps failing
- WHEN the dispatch deadline passes
- THEN the controller acknowledges the message
- AND it increments `octoba_dead_letter_failed_total`

### Requirement: Permissions

The controller SHALL use the shared NATS credential. It SHALL need stream read, stream info, stream update, consumer management, and publish access to dead letters.

The controller ServiceAccount SHALL update `OctobaConfig/status` and manage the resources it owns. See [Cluster Config](cluster-config.md#requirement-controller-permissions).

#### Scenario: Controller manages its resources

- GIVEN the controller ServiceAccount
- WHEN it updates status, creates a WorkflowTemplate, and manages a consumer
- THEN the API server and NATS allow each request

#### Scenario: No dispatch access outside the repo namespaces

- GIVEN a namespace outside `repoNamespaces`
- WHEN the controller tries to create a Workflow there
- THEN the API server rejects the request
