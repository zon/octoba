# Consumer Design

How the dispatcher consumes the application stream.

## Ownership

`octoba apply` writes one [dispatcher ConfigMap](argo.md#dispatcher) per `.octoba/*.yaml` config file. The dispatcher creates one durable consumer for each ConfigMap and owns its lifecycle.

The consumer name is `octoba-<hash>`. The hash uses the [normalized repository identifier](commands.md#octoba-apply) and the config name. The name uses only characters NATS allows in a durable name. The description holds both values.

The dispatcher syncs ConfigMaps and `octoba-` consumers on startup, reconnect, and a periodic interval. It creates missing consumers, updates filters, and deletes consumers with no ConfigMap.

## Filters

A consumer filters on the ConfigMap's workflow subject patterns. The dispatcher still matches each pattern locally. If one pattern covers another, the filter list keeps the broader pattern. For example, `orders.*` covers `orders.created`, so the filter list holds `orders.*`. The dispatcher matches both workflows.

NATS allows partial overlaps. The dispatcher treats a duplicate delivery from an overlap as the same message.

The dispatcher deletes the consumer when the ConfigMap has no workflow patterns. A dead-letter subject that does not trigger a workflow is not a filter. It is only a destination.

Two ConfigMaps may use the same subject pattern. Both receive the message and create their own workflows. This is intentional.

## Start Position

`octoba apply` records the stream creation time and an activation sequence in the dispatcher ConfigMap. The activation sequence is the next stream sequence at apply time. A new workflow processes only messages at or after that sequence.

A durable consumer resumes from its saved position after a dispatcher restart. For a new ConfigMap, the dispatcher creates the consumer with `DeliverByStartSequence` at the earliest workflow activation sequence. It does not replay messages before an activation sequence.

Re-applying a ConfigMap keeps the activation sequence for each workflow with the same name. A workflow that changes patterns keeps its sequence. Deleting and re-adding a workflow assigns a new sequence.

If the stream creation time differs from the ConfigMap value, the dispatcher stops dispatching that ConfigMap and records an error metric. `octoba apply` resets the activation sequences. The dispatcher then deletes and recreates the consumer.

## Updates

The dispatcher updates the consumer's filters in place. The consumer keeps its position. This requires NATS 2.10 or later. It does not recreate the consumer during a normal ConfigMap update.

`octoba apply` adds new stream subjects before it writes the dispatcher ConfigMap. The dispatcher can then update the consumer with valid filters.

## Delete

The dispatcher deletes the consumer when it sees the ConfigMap deletion. A dispatcher restart also removes `octoba-` consumers with no ConfigMap. The stream keeps its messages and subjects. See [`octoba delete`](commands.md#octoba-delete).

## Settings

* Pull consumer with explicit acknowledgment
* `AckWait` longer than the longest dispatch attempt
* `MaxDeliver` set to `-1`, so the dispatcher controls the attempt limit
* `MaxAckPending` set to 1 for each consumer, so the dispatcher keeps stream order
* `NakWithDelay` with a bounded backoff for a retryable create failure

The dispatcher processes one message at a time for each consumer. This keeps stream order.

## Dispatch

The dispatcher processes only the workflows in the ConfigMap that owns the consumer. It creates one Workflow for each matching workflow. It acknowledges the message when no workflow matches. Otherwise, it acknowledges when every matching workflow has a Workflow or a dead letter, or when it has abandoned the workflow. See [Dead Letter](dead-letter.md#dispatch) for retry, deadline, and metrics.

## Active Dispatcher

The dispatcher Deployment runs one replica with the `Recreate` strategy. Two active replicas would share a consumer and break stream order. Dispatch stops until the pod restarts.

## Permissions

The dispatcher credential can read the stream and stream info, manage consumers, and publish dead letters. It does not need stream update.
