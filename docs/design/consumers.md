# Consumers Design

How the controller consumes the application stream.

## Ownership

[`octoba apply`](commands.md#octoba-apply) writes one [`OctobaConfig`](octoba-config.md) per repository. The [controller](controller.md) creates one durable consumer for each config and owns its lifecycle.

The consumer name is `octoba-<hash>`. The hash uses the repository identifier. The name uses only characters NATS allows in a durable name. The description holds the repository host and path.

The controller reconciles configs, `octoba-` consumers, and their status on startup, reconnect, and a periodic interval. It creates missing consumers, replaces changed consumers, and deletes consumers with no config.

## Filters

A consumer filters on the config's trigger subject patterns. The controller still matches each pattern locally. If one pattern covers another, the filter list keeps the broader pattern. For example, `orders.*` covers `orders.created`, so the filter list holds `orders.*`. The controller matches both triggers.

NATS rejects a filter list where one pattern covers another. It accepts patterns that partly overlap.

The filter list follows the number of trigger patterns. Octoba sets no separate filter limit. A config that is too large fails the [OctobaConfig size check](octoba-config.md#size).

Schedules have no subject patterns and are not part of any filter.

The controller deletes the consumer when the config has no trigger patterns. A dead-letter subject that does not trigger a workflow is not a filter. It is only a destination.

Two configs may use the same subject pattern. Both receive the message and create their own workflows. This is intentional.

## State

The controller writes the applied state to `OctobaConfig.status`: the epoch, `resume`, consumer name, and each trigger pattern's activation sequence. See [OctobaConfig Status](octoba-config.md#status).

The controller updates `resume` when it replaces the consumer. It may also update `resume` during dispatch to keep a later replay short.

## Change

A consumer-relevant change is a change to one of these values:

* The set of trigger workflow names
* A trigger subject pattern
* A pattern activation sequence
* The stream epoch

The controller replaces the consumer on a consumer-relevant change. It deletes the old consumer and creates a new one that filters only on the new patterns. It does not keep the old filters.

The controller reloads other config changes in place. A schedule change does not replace the consumer.

## Replace

The controller replaces a consumer in this order:

1. Stop pulling.
2. Check each new filter against the stream subjects. Do not delete the old consumer when a filter is invalid. Set `Ready=False` and record an error metric.
3. Compute the start sequence. See [Start Position](#start-position).
4. Write `status` with the new epoch, `resume` set to the start sequence, and the new trigger set.
5. Delete the old consumer.
6. Create the new consumer at the start sequence with the new filters.
7. Resume pulling.

A crash after step 4 leaves the start sequence in `status`. On restart, the controller creates the consumer at `resume`.

A crash before step 4 leaves the old consumer. On restart, the controller computes the start sequence again.

A replacement resets the message delivery count. A workflow may get its attempts again after a replacement.

## Start Position

The start sequence is the lower of these values:

* The old consumer's next unprocessed sequence, `AckFloor.Stream + 1`. When the consumer has no ack, use its `OptStartSeq`
* The earliest activation sequence among the added or changed patterns

When no pattern has a new or changed activation sequence, the start sequence is the old position. The start sequence is at least 1.

The lower value keeps two cases correct:

* Unchanged patterns keep their backlog when the controller is behind
* Added and changed patterns start at their activation sequence

A message triggers a workflow when it matches a pattern whose activation sequence is at or before the message sequence. The controller checks this for every message.

## Startup

The controller checks `status`, the `OctobaConfig` spec, and the consumer on startup:

* The epoch differs. The controller treats every pattern as new, replaces the consumer, and records the new epoch
* The consumer exists and `status` matches the spec. The controller attaches at the saved position
* The consumer exists and `status` differs. The controller replaces the consumer. See [Replace](#replace)
* The consumer is missing and `status` matches. The controller creates it at `resume`
* The consumer is missing and `status` differs. The controller uses `resume` as the old position, writes `status`, and creates the consumer at the start sequence
* `status` is missing. The controller treats every pattern as new, writes `status`, and replaces the consumer

A restart with no change attaches to the existing consumer. It does not replay messages.

The controller compares the live stream creation time with `status.epoch` on each sync. When they differ, it resets the activation sequences to the next stream sequence and replaces the consumer.

## Delete

[`octoba delete`](commands.md#octoba-delete) deletes the `OctobaConfig` and waits for its finalizer. The finalizer stops dispatch and deletes the consumer.

The controller also deletes consumers with no config on startup. It waits for the config list to sync before it deletes.

A re-applied config is a new config. Its trigger patterns start at new activation sequences. The controller does not process messages published while the config was absent.

## Settings

* Pull consumer with explicit acknowledgment
* `AckWait` longer than the longest dispatch attempt
* `MaxDeliver` set to `-1`, so the controller controls the attempt limit
* `MaxAckPending` set to 1 for each consumer, so the controller keeps stream order
* `NakWithDelay` with a bounded backoff for a retryable create failure

The controller processes one message at a time for each consumer. This keeps stream order.

## Dispatch

The controller processes only the triggers in the config that owns the consumer. It creates one Workflow for each matching trigger. The [cluster dispatch attempts](cluster-config.md#limits) bound the number of deliveries. It acknowledges the message when no trigger matches. Otherwise, it acknowledges when every matching trigger has a Workflow or a dead letter. It also acknowledges when it has abandoned the workflow. See [Dead Letter](dead-letter.md#dispatch) for retry, deadline, and metrics.

Dispatch is safe to repeat. A message delivered again finds the existing Workflow and counts it as created. See [Argo Workflows](argo.md#workflows) for the Workflow name. When the workflow TTL deletes the Workflow, the controller creates a new one.

## Active Controller

The controller Deployment runs one replica with the `Recreate` strategy. Two active replicas would share a consumer and race on its replacement. Dispatch stops until the pod restarts.

## Permissions

The controller uses the shared NATS credential. It needs stream read and stream info, stream update, consumer management, and publish access to dead letters. See [Cluster Config](cluster-config.md#trust).

The controller ServiceAccount can update `OctobaConfig/status` and manage the resources it owns. See [Controller](controller.md#permissions).
