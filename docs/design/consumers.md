# Consumers Design

How the dispatcher consumes the application stream.

## Ownership

`octoba apply` writes one [dispatcher ConfigMap](argo.md#dispatcher) per `.octoba/*.yaml` config file. The dispatcher creates one durable consumer for each ConfigMap and owns its lifecycle.

The consumer name is `octoba-<hash>`. The hash uses the [repository identifier](commands.md#octoba-apply) and the config name. The name uses only characters NATS allows in a durable name. The description holds both values.

The dispatcher syncs ConfigMaps, `octoba-` consumers, and state ConfigMaps on startup, reconnect, and a periodic interval. It creates missing consumers, replaces changed consumers, and deletes consumers with no ConfigMap.

## Filters

A consumer filters on the ConfigMap's workflow subject patterns. The dispatcher still matches each pattern locally. If one pattern covers another, the filter list keeps the broader pattern. For example, `orders.*` covers `orders.created`, so the filter list holds `orders.*`. The dispatcher matches both workflows.

NATS rejects a filter list where one pattern covers another. It accepts patterns that partly overlap.

The filter list follows the number of workflow patterns. Octoba sets no separate filter limit. A config that is too large fails the [dispatcher ConfigMap size check](commands.md#octoba-apply).

The dispatcher deletes the consumer when the ConfigMap has no workflow patterns. A dead-letter subject that does not trigger a workflow is not a filter. It is only a destination.

Two ConfigMaps may use the same subject pattern. Both receive the message and create their own workflows. This is intentional.

## State

The dispatcher writes one state ConfigMap for each dispatcher ConfigMap. Its name is `octoba-<hash>-state`. It records the applied state.

```yaml
epoch: "2026-12-02T12:00:00Z"
resume: 42
workflows:
  orders-created:
    patterns:
      orders.created: 40
      orders.shipped: 101
```

* `epoch` is the stream creation time the consumer was built against
* `resume` is the next stream sequence. The dispatcher creates a missing consumer at this sequence
* `workflows` holds each applied workflow name and its subject patterns with their activation sequences

The state ConfigMap carries `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/component: dispatcher-state`, `app.kubernetes.io/instance: <config>`, and the `octoba.io/repo` annotation. It has no `part-of` label, so [`octoba apply`](commands.md#octoba-apply) does not manage it. [`octoba delete`](commands.md#octoba-delete) deletes it.

The dispatcher updates `resume` when it replaces the consumer. It may also update `resume` during dispatch to keep a later replay short.

## Change

A consumer-relevant change is a change to one of these values:

* The set of workflow names
* A workflow subject pattern
* A pattern activation sequence
* The stream epoch

The dispatcher replaces the consumer on a consumer-relevant change. It deletes the old consumer and creates a new one that filters only on the new patterns. The old filters are not kept.

The dispatcher reloads other ConfigMap changes in place.

## Replace

The dispatcher replaces a consumer in this order:

1. Stop pulling.
2. Check each new filter against the stream subjects. Do not delete the old consumer when a filter is invalid. Record an error metric.
3. Compute the start sequence. See [Start Position](#start-position).
4. Write the state ConfigMap with the new epoch, `resume` set to the start sequence, and the new workflow set.
5. Delete the old consumer.
6. Create the new consumer at the start sequence with the new filters.
7. Resume pulling.

A crash after step 4 leaves the start sequence in the state ConfigMap. On restart, the dispatcher creates the consumer at `resume`.

A crash before step 4 leaves the old consumer. On restart, the dispatcher computes the start sequence again.

A replacement resets the message delivery count. A workflow may get its attempts again after a replacement.

## Start Position

The start sequence is the lower of these values:

* The old consumer's next unprocessed sequence, `AckFloor.Stream + 1`. When the consumer has no ack, use its `OptStartSeq`
* The earliest activation sequence among the added or changed patterns

When no pattern has a new or changed activation sequence, the start sequence is the old position. The start sequence is at least 1.

The lower value keeps two cases correct:

* Unchanged patterns keep their backlog when the dispatcher is behind
* Added and changed patterns start at their activation sequence

A message triggers a workflow when it matches a pattern whose activation sequence is at or before the message sequence. The dispatcher checks this for every message.

## Startup

The dispatcher reconciles the state ConfigMap, the dispatcher ConfigMap, and the consumer on startup:

* The epoch differs. The dispatcher treats every pattern as new and replaces the consumer
* The consumer exists and the state matches the dispatcher ConfigMap. The dispatcher attaches at the saved position
* The consumer exists and the state differs. The dispatcher replaces the consumer. See [Replace](#replace)
* The consumer is missing and the state matches. The dispatcher creates it at `resume`
* The consumer is missing and the state differs. The dispatcher uses `resume` as the old position and writes the state. It creates the consumer at the start sequence
* The state is missing. The dispatcher creates it from the dispatcher ConfigMap. When the consumer exists, it attaches at the saved position. Otherwise it creates the consumer at the earliest activation sequence

A restart with no change attaches to the existing consumer. It does not replay messages.

The dispatcher compares the live stream creation time with the epoch in the dispatcher ConfigMap on each sync. When they differ, it stops the ConfigMap and records an error metric. [`octoba apply`](commands.md#octoba-apply) resets the epoch and activation sequences. The next sync replaces the consumer.

## Delete

[`octoba delete`](commands.md#octoba-delete) deletes the consumer and the state ConfigMap. The dispatcher also deletes them when it sees the ConfigMap deletion.

On startup, the dispatcher deletes `octoba-` consumers and state ConfigMaps with no ConfigMap. It waits for the ConfigMap list to sync before it deletes.

A re-applied ConfigMap is a new config. Its patterns start at new activation sequences. Messages published while the ConfigMap was absent are not processed.

## Settings

* Pull consumer with explicit acknowledgment
* `AckWait` longer than the longest dispatch attempt
* `MaxDeliver` set to `-1`, so the dispatcher controls the attempt limit
* `MaxAckPending` set to 1 for each consumer, so the dispatcher keeps stream order
* `NakWithDelay` with a bounded backoff for a retryable create failure

The dispatcher processes one message at a time for each consumer. This keeps stream order.

## Dispatch

The dispatcher processes only the workflows in the ConfigMap that owns the consumer. It creates one Workflow for each matching workflow. The [cluster dispatch attempts](cluster-config.md#limits) bound the number of deliveries. It acknowledges the message when no workflow matches. Otherwise, it acknowledges when every matching workflow has a Workflow or a dead letter, or when it has abandoned the workflow. See [Dead Letter](dead-letter.md#dispatch) for retry, deadline, and metrics.

Dispatch is idempotent. The Workflow name includes the stream epoch and the message sequence. A message delivered again finds the existing Workflow and counts it as created. When the workflow TTL deletes the Workflow, the dispatcher creates a new one. See [Argo Workflows](argo.md#workflows).

## Active Dispatcher

The dispatcher Deployment runs one replica with the `Recreate` strategy. Two active replicas would share a consumer and race on its replacement. Dispatch stops until the pod restarts.

## Permissions

The dispatcher uses the shared NATS credential. It needs stream read and stream info, consumer management, and publish access to dead letters. The credential also allows stream updates for other commands. See [Cluster Config](cluster-config.md#trust).

The dispatcher ServiceAccount can create, read, update, and delete state ConfigMaps in the Octoba namespace.
