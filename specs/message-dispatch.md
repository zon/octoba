# Message Dispatch Specification

## Purpose

Turn stream messages into Argo Workflows. The dispatcher owns one durable consumer per dispatcher ConfigMap, tracks the stream position in state ConfigMaps, and retries or dead-letters messages it cannot dispatch. See [Consumers Design](../docs/design/consumers.md), [Argo Workflows Design](../docs/design/argo.md), and [Dead Letter Design](../docs/design/dead-letter.md).

## Requirements

### Requirement: Dispatcher Service

`octoba dispatcher` SHALL run the cluster-wide dispatcher service. It SHALL read its NATS URL, auth method, TLS setting, stream, dispatch attempt limit, dispatch timeout, and workflow TTL from the environment that the [Helm chart](cluster-config.md#requirement-dispatcher-deployment) renders. It SHALL read the NATS credential files from the mounted Secret.

It SHALL list and watch the dispatcher ConfigMaps in the namespace it runs in. A dispatcher ConfigMap carries `app.kubernetes.io/component: dispatcher`. The dispatcher SHALL reconcile every dispatcher ConfigMap on startup, after a NATS or Kubernetes reconnect, and on a periodic interval.

A failure for one config file MUST NOT stop the other config files. A missing setting or an initial connection failure MUST exit non-zero so the Deployment restarts.

#### Scenario: ConfigMaps are reconciled on startup

- GIVEN two dispatcher ConfigMaps in the Octoba namespace
- WHEN the dispatcher starts
- THEN it reconciles both config files
- AND each ConfigMap has its consumer

#### Scenario: One config file fails alone

- GIVEN two dispatcher ConfigMaps where one cannot be consumed
- WHEN the dispatcher reconciles both
- THEN the failing config file records an error
- AND the other config file still dispatches messages

#### Scenario: Reconnect resyncs consumers

- GIVEN a running dispatcher with consumers that changed while the connection was down
- WHEN the dispatcher reconnects
- THEN it reconciles every dispatcher ConfigMap again

#### Scenario: Missing setting stops startup

- GIVEN no `NATS_URL` in the dispatcher environment
- WHEN the dispatcher starts
- THEN it exits non-zero with an error naming the missing setting

### Requirement: Dispatcher Deployment

The Helm chart SHALL run `octoba dispatcher` as a single-replica Deployment with the `Recreate` strategy and the dispatcher ServiceAccount. It SHALL mount the cluster config NATS Secret at `/etc/octoba/nats` in the dispatcher pod. The shared credential MUST allow stream read and stream info, consumer management, and dead-letter publish.

The chart SHALL create the dispatcher ServiceAccount. It SHALL list and watch dispatcher ConfigMaps, create and read Workflows in repo namespaces, and create, read, update, and delete dispatcher state ConfigMaps.

#### Scenario: Deployment runs the dispatcher with credentials

- GIVEN a cluster config that references the `nats` Secret
- WHEN the user reads the dispatcher Deployment
- THEN its container runs `octoba dispatcher`
- AND the `nats` Secret is mounted for the dispatcher
- AND the Deployment uses one replica and the `Recreate` strategy

### Requirement: Consumer Ownership

The dispatcher SHALL create one durable pull consumer for each dispatcher ConfigMap and own its lifecycle. The consumer name MUST be `octoba-<hash>`. The hash MUST use the repository identifier and config name. The name MUST use only characters NATS allows in a durable name. The description SHALL hold both values.

The dispatcher SHALL delete the consumer when its dispatcher ConfigMap is gone.

#### Scenario: One consumer per ConfigMap

- GIVEN two dispatcher ConfigMaps for the same repository
- WHEN the dispatcher reconciles them
- THEN the stream holds one consumer for each ConfigMap
- AND each consumer name uses its own config name

#### Scenario: Consumer deletion

- GIVEN a dispatcher ConfigMap that was deleted from the cluster
- WHEN the dispatcher reconciles
- THEN its consumer is gone
- AND the other consumers are unchanged

### Requirement: Consumer Filters

The consumer filter list SHALL hold the subject patterns of the workflows in the dispatcher ConfigMap. Each pattern SHALL appear once. When one pattern covers another, the list MUST keep only the broader pattern. A pattern covers another when every subject that matches the other also matches it. Partly overlapping patterns SHALL both stay.

The dispatcher MUST still match each workflow's own patterns locally, so one filter may select a message for several workflows. A dead-letter subject that triggers no workflow is not a filter. Two dispatcher ConfigMaps that use the same pattern SHALL each receive the message.

A dispatcher ConfigMap with no workflow patterns MUST have its consumer deleted.

#### Scenario: Broader pattern replaces a covered pattern

- GIVEN one workflow with `orders.*` and another with `orders.created`
- WHEN the consumer is created
- THEN its filter list holds `orders.*`
- AND a message on `orders.created` can trigger both workflows

#### Scenario: Partial overlap keeps both patterns

- GIVEN workflows with `orders.*` and `*.created`
- WHEN the consumer is created
- THEN its filter list holds both patterns

#### Scenario: Dead-letter subject is not a filter

- GIVEN a workflow with subject `orders.created` and dead letter `orders.failed`
- AND no workflow uses `orders.failed` as a subject
- WHEN the consumer is created
- THEN its filter list holds only `orders.created`

#### Scenario: No patterns deletes the consumer

- GIVEN a dispatcher ConfigMap with no workflow subject patterns
- WHEN the dispatcher reconciles it
- THEN the consumer is deleted or not created

#### Scenario: Shared pattern feeds both configs

- GIVEN two dispatcher ConfigMaps that both use `orders.created`
- WHEN a message is published on `orders.created`
- THEN each config file receives the message
- AND each creates its own Workflows

### Requirement: Dispatcher State

The dispatcher SHALL keep one state ConfigMap for each dispatcher ConfigMap. Its name MUST be `<consumer-name>-state`. It SHALL record the stream epoch the consumer was built against, the next stream sequence (`resume`), and each workflow's subject patterns with their activation sequences.

The state ConfigMap SHALL carry `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/component: dispatcher-state`, `app.kubernetes.io/instance: <config>`, and the `octoba.io/repo` annotation. It MUST NOT carry `app.kubernetes.io/part-of`, so [`octoba apply`](repository-apply.md#requirement-apply-command) does not manage it. [`octoba delete`](repository-apply.md#requirement-delete-command) and the dispatcher SHALL delete it.

#### Scenario: State contents

- GIVEN a consumer built against epoch `2026-12-02T12:00:00Z`
- AND a workflow `orders-created` with patterns `orders.created` at sequence 40 and `orders.shipped` at sequence 101
- WHEN the state ConfigMap is read
- THEN it records that epoch, the resume sequence, and both patterns with their sequences

#### Scenario: State ownership

- GIVEN a state ConfigMap
- WHEN its labels are read
- THEN it carries the dispatcher-state component and the config instance
- AND it has no part-of label

### Requirement: Consumer Change and Replacement

A consumer-relevant change is a change to the set of workflow names, a workflow subject pattern, a pattern activation sequence, or the stream epoch. The dispatcher SHALL replace the consumer on a consumer-relevant change. It SHALL reload other ConfigMap changes in place.

A replacement SHALL follow this order:

1. Stop pulling.
2. Check each new filter against the stream subjects. When a filter is invalid, MUST keep the old consumer and record an error metric.
3. Compute the start sequence.
4. Write the state ConfigMap with the new epoch, `resume` set to the start sequence, and the new workflow set.
5. Delete the old consumer.
6. Create the new consumer at the start sequence with the new filters.
7. Resume pulling.

A crash after the state write MUST leave the start sequence in the state ConfigMap, and the next reconciliation MUST create the consumer at `resume`. A crash before the state write MUST leave the old consumer, and the next reconciliation MUST compute the start sequence again. A replacement MUST reset the message delivery count.

#### Scenario: Replacement follows the state write order

- GIVEN a running consumer and a consumer-relevant config change
- WHEN the dispatcher replaces the consumer
- THEN it writes the new state before it deletes the old consumer
- AND it creates the new consumer with only the new filters

#### Scenario: Invalid filter keeps the old consumer

- GIVEN a new filter that the stream rejects
- WHEN the dispatcher replaces the consumer
- THEN the old consumer still exists
- AND the dispatcher records an error metric

#### Scenario: Crash after the state write

- GIVEN a replacement that wrote the state and stopped before it created the new consumer
- WHEN the dispatcher starts again
- THEN it creates the consumer at the recorded `resume`

#### Scenario: Crash before the state write

- GIVEN a replacement that stopped before it wrote the state
- WHEN the dispatcher starts again
- THEN the old consumer still exists
- AND the dispatcher computes the start sequence again

#### Scenario: Replacement resets delivery count

- GIVEN a message with deliveries from the old consumer
- WHEN the dispatcher replaces the consumer
- THEN the message may get its attempts again

#### Scenario: Other changes reload in place

- GIVEN a running consumer and a change only to a workflow target namespace or dead-letter subject
- WHEN the dispatcher reconciles
- THEN it keeps the consumer
- AND it uses the new ConfigMap values for dispatch

### Requirement: Start Position

The start sequence SHALL be the lower of the old consumer position and the earliest activation sequence among the added or changed patterns. The old consumer position is `AckFloor.Stream + 1`, or `OptStartSeq` when the consumer has no acknowledgment. The start sequence MUST be at least 1.

When no pattern has a new or changed activation sequence, the start sequence SHALL be the old consumer position.

A message SHALL trigger a workflow only when it matches a workflow pattern whose activation sequence is at or before the message sequence.

#### Scenario: Unchanged patterns keep their backlog

- GIVEN an old position of 100 and no changed pattern
- WHEN the dispatcher replaces the consumer
- THEN the start sequence is 100

#### Scenario: Changed pattern starts at its activation

- GIVEN an old position of 100 and a changed pattern activation of 40
- WHEN the dispatcher replaces the consumer
- THEN the start sequence is 40

#### Scenario: Start sequence is at least one

- GIVEN an old position of 0
- WHEN the dispatcher creates the consumer
- THEN the start sequence is 1

#### Scenario: Activation gates old messages

- GIVEN a pattern with activation sequence 100
- WHEN a message at sequence 99 matches it
- THEN the workflow does not trigger
- AND the message is acknowledged when no other workflow matches

### Requirement: Startup Reconciliation

On startup the dispatcher SHALL compare the state ConfigMap, the dispatcher ConfigMap, and the consumer:

* When the state epoch differs from the dispatcher ConfigMap epoch, it SHALL treat every pattern as new and replace the consumer.
* When the consumer exists with the filters in the state and the state matches the dispatcher ConfigMap, it SHALL attach at the saved position.
* When the consumer exists and either its filters or the state differ, it SHALL replace the consumer.
* When the consumer is missing and the state matches, it SHALL create it at `resume`.
* When the consumer is missing and the state differs, it SHALL use `resume` as the old position, write the state, and create the consumer at the start sequence.
* When the state is missing, it SHALL create it from the dispatcher ConfigMap. When the consumer exists, it SHALL attach at the saved position. Otherwise it SHALL create the consumer at the earliest activation sequence.

A restart with no change MUST attach to the existing consumer and MUST NOT replay acknowledged messages.

#### Scenario: State epoch differs

- GIVEN a state epoch from an older stream and a dispatcher ConfigMap with a new epoch
- WHEN the dispatcher starts
- THEN it replaces the consumer

#### Scenario: Consumer and state match

- GIVEN a consumer whose filters match the state and a state that matches the dispatcher ConfigMap
- WHEN the dispatcher starts
- THEN it attaches at the saved position
- AND it does not replay acknowledged messages

#### Scenario: Consumer filters differ

- GIVEN a consumer with older filters and a state that matches the dispatcher ConfigMap
- WHEN the dispatcher starts
- THEN it replaces the consumer

#### Scenario: Consumer is missing

- GIVEN a matching state with `resume` 42 and no consumer
- WHEN the dispatcher starts
- THEN it creates the consumer at sequence 42

#### Scenario: Consumer is missing and state differs

- GIVEN a state with `resume` 42 that differs from the dispatcher ConfigMap and no consumer
- WHEN the dispatcher starts
- THEN it writes the state
- AND it creates the consumer at the start sequence computed from 42

#### Scenario: State is missing

- GIVEN a dispatcher ConfigMap with no state ConfigMap
- WHEN the dispatcher starts
- THEN it creates the state from the ConfigMap
- AND it attaches to an existing consumer or creates one at the earliest activation sequence

### Requirement: Stream Epoch Mismatch

The dispatcher SHALL compare the live stream creation time with the epoch in the dispatcher ConfigMap on each reconciliation. When they differ, it MUST stop the config file without dispatching, record an error metric, and leave the consumer in place.

[`octoba apply`](repository-apply.md#requirement-activation-sequences) resets the epoch and activation sequences. The next reconciliation SHALL replace the consumer against the new epoch.

#### Scenario: Recreated stream stops dispatch

- GIVEN a dispatcher ConfigMap with an older stream epoch
- AND a stream that was recreated with a new epoch
- WHEN the dispatcher reconciles
- THEN it dispatches no message for that config file
- AND it records an error metric
- AND the consumer remains

#### Scenario: Reapply resumes dispatch

- GIVEN a stopped config file after a stream recreation
- WHEN the user runs `octoba apply`
- AND the dispatcher reconciles again
- THEN it replaces the consumer against the new epoch
- AND it dispatches new messages

### Requirement: Delete and Cleanup

The dispatcher SHALL delete the consumer and the state ConfigMap when it sees its dispatcher ConfigMap deletion. On startup it SHALL delete `octoba-` consumers and state ConfigMaps with no dispatcher ConfigMap. It MUST wait for the dispatcher ConfigMap list to sync before it deletes orphans.

A re-applied ConfigMap is a new config. Its patterns MUST start at new activation sequences, and messages published while the ConfigMap was absent MUST NOT be processed.

#### Scenario: Config deletion removes consumer and state

- GIVEN a dispatcher ConfigMap with a consumer and state ConfigMap
- WHEN the ConfigMap is deleted and the dispatcher reconciles
- THEN the consumer and state ConfigMap are gone

#### Scenario: Startup removes orphans

- GIVEN an `octoba-` consumer and a state ConfigMap with no dispatcher ConfigMap
- WHEN the dispatcher starts
- THEN both are deleted

#### Scenario: Reapply skips absent-period messages

- GIVEN a config file that was deleted and re-applied
- WHEN messages were published while it was absent
- THEN the re-applied patterns do not trigger workflows for those messages

### Requirement: Consumer Settings

The dispatcher SHALL use a pull consumer with explicit acknowledgment. `AckWait` MUST be longer than the longest dispatch attempt. `MaxDeliver` MUST be `-1`, so the dispatcher controls the attempt limit. `MaxAckPending` MUST be `1`, so the dispatcher keeps stream order. A retryable create failure SHALL use `NakWithDelay` with a bounded backoff.

The dispatcher SHALL process one message at a time for each consumer.

#### Scenario: Consumer settings

- GIVEN a created consumer
- WHEN its configuration is read
- THEN it is a pull consumer with explicit acknowledgment
- AND `MaxDeliver` is `-1`
- AND `MaxAckPending` is `1`
- AND `AckWait` exceeds the dispatch attempt time

#### Scenario: Stream order is kept

- GIVEN two messages in stream order
- WHEN the dispatcher processes both
- THEN it starts the second only after it acknowledges the first

### Requirement: Workflow Dispatch

The dispatcher SHALL process only the workflows in the ConfigMap that owns the consumer. For each workflow whose pattern matches the message subject and whose activation sequence is at or before the message sequence, it SHALL create one Workflow in the workflow namespace. It MUST NOT copy the message body or resolve input mapping.

A Workflow SHALL run the workflow's WorkflowTemplate. It SHALL pass the stream name, stream epoch, message sequence, source subject, target namespace, and configured workflow name as parameters.

The Workflow name SHALL be derived from the configured workflow name, stream name, stream epoch, and message sequence. It SHALL truncate the configured name and append a short hash of those values, so the name is at most 63 characters. A message delivered again MUST find the existing Workflow and count it as created. When the Workflow TTL has deleted it, a later delivery SHALL create a new Workflow.

The dispatcher SHALL acknowledge the message when no workflow matches. Otherwise it SHALL acknowledge only when every matching Workflow exists, has a dead letter, or was abandoned. A matching workflow that is not yet resolved keeps the message unacknowledged.

#### Scenario: One Workflow per matching workflow

- GIVEN a message that matches two workflows in one config file
- WHEN the dispatcher processes it
- THEN it creates one Workflow for each workflow
- AND each Workflow uses its own template and namespace

#### Scenario: Non-matching workflows are ignored

- GIVEN a message that matches no workflow in the file
- WHEN the dispatcher processes it
- THEN it creates no Workflow
- AND it acknowledges the message

#### Scenario: Workflow parameters

- GIVEN a message at sequence 42 on `orders.created`
- WHEN the Workflow is created
- THEN it passes the stream, epoch, sequence, subject, namespace, and workflow name to the template

#### Scenario: Redelivery is idempotent

- GIVEN a message whose Workflow already exists
- WHEN the message is delivered again
- THEN the dispatcher creates no second Workflow
- AND it counts the existing Workflow as created

#### Scenario: Deleted Workflow is recreated

- GIVEN a message whose Workflow was removed by its TTL
- WHEN the message is delivered again
- THEN the dispatcher creates a new Workflow

#### Scenario: Workflow name length

- GIVEN a long configured workflow name
- WHEN the dispatcher creates a Workflow
- THEN the name is at most 63 characters

### Requirement: Dispatch Retry and Abandon

The dispatcher SHALL retry the message until the cluster dispatch attempts run out or the dispatch timeout passes. It SHALL measure the timeout from the source message timestamp. A dispatcher restart MUST NOT reset the delivery count or the timeout.

A workflow becomes resolved when its Workflow exists, its dead letter is published, or the dispatcher abandons it. On redelivery, the dispatcher SHALL retry only unresolved workflows.

Once the attempts run out or the timeout passes, the dispatcher MUST stop creating Workflows. It SHALL publish a dead letter for each unresolved workflow that has one. It SHALL abandon each unresolved workflow without a dead letter and increment `octoba_dispatch_abandoned_total` with the workflow name. It SHALL acknowledge the message once every matching workflow is resolved.

A consumer replacement resets the delivery count. A Workflow that already exists still counts as created.

#### Scenario: A retry creates the Workflow

- GIVEN a Workflow create failure below the dispatch attempt limit
- WHEN the dispatcher retries the message
- THEN a later attempt creates the Workflow
- AND it acknowledges the message

#### Scenario: Attempts run out with a dead letter

- GIVEN an unresolved workflow with a dead letter at the dispatch attempt limit
- WHEN the last attempt fails
- THEN the dispatcher publishes the dead letter
- AND it acknowledges the message

#### Scenario: Attempts run out without a dead letter

- GIVEN an unresolved workflow without a dead letter at the dispatch attempt limit
- WHEN the last attempt fails
- THEN the dispatcher abandons the workflow
- AND it increments `octoba_dispatch_abandoned_total` with the workflow name
- AND it acknowledges the message

#### Scenario: Timeout stops dispatch

- GIVEN a source message older than `limits.dispatchTimeout`
- WHEN the dispatcher processes it
- THEN it creates no new Workflow
- AND it resolves each unresolved workflow

#### Scenario: Restart keeps the delivery count

- GIVEN a message that failed twice before a dispatcher restart
- WHEN the dispatcher retries it
- THEN it continues from the same delivery count
- AND it keeps the same timeout

### Requirement: Dispatch Dead Letters

A dispatch dead letter SHALL carry the envelope and headers in the [Dead Letter Design](../docs/design/dead-letter.md#envelope) with phase `dispatch`. The attempt MUST be the delivery count capped at the dispatch attempt limit. The error SHALL name the dispatch failure.

The dispatcher SHALL publish a header-only failure when the source body is not JSON or the envelope does not fit `limits.natsPayload`. It SHALL set `Nats-Msg-Id` from the source stream, stream epoch, message sequence, target namespace, workflow name, and phase, so a retry within the duplicate window does not publish a second dead letter.

When the publish fails, the dispatcher MUST NOT acknowledge the message, so the stream delivers it again. At the dispatch timeout it SHALL acknowledge the message and increment `octoba_dead_letter_failed_total` with the workflow name. The source message SHALL remain in the stream.

#### Scenario: Dispatch dead letter contents

- GIVEN an unresolved workflow with a dead letter at the attempt limit
- WHEN the dispatcher publishes the dead letter
- THEN the envelope has phase `dispatch`, the workflow name, namespace, attempt, error, and time
- AND it holds the source message subject, sequence, headers, and body
- AND the headers carry the `Octoba-` values

#### Scenario: Header-only failure

- GIVEN a source message with a non-JSON body
- WHEN the dispatcher publishes the dead letter
- THEN the dead letter has no body
- AND it sets `Octoba-Body-Missing: true`

#### Scenario: Duplicate dead letter

- GIVEN a dead letter already published for a workflow
- WHEN the message is delivered again within the duplicate window
- THEN the stream stores only one dead letter

#### Scenario: Failed dead-letter publish

- GIVEN a dead letter publish that fails before the timeout
- WHEN the message is delivered again
- THEN the dispatcher does not acknowledge it
- AND it retries the publish

#### Scenario: Timeout acknowledges a failed publish

- GIVEN a dead letter publish that keeps failing until the dispatch timeout
- WHEN the dispatcher processes the message
- THEN it acknowledges the message
- AND it increments `octoba_dead_letter_failed_total` with the workflow name
- AND the source message remains in the stream
