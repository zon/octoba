# Dead Letter Design

How Octoba handles messages that a workflow cannot process.

## Failure Points

A message can fail in two places:

* Dispatch — the dispatcher cannot create the Workflow. Octoba has not acknowledged the message.
* Work — the workflow command, input fetch, or output publish fails. Octoba has already acknowledged the message.

Dispatch publishes a dead letter when the attempts run out or the dispatch deadline passes. Work publishes one when its attempts run out or it cannot fetch the source message.

## Config

A dead letter is an object:

```yaml
subject: string   # required
attempts: integer # default: 5 for dispatch, 1 for work
```

`subject` names the NATS subject that receives the failure. It must be a literal subject. It cannot use input mapping. `attempts` is the number of total tries before Octoba publishes the dead letter. It must be 1 or more.

For dispatch, each workflow uses its own `attempts` value. The value counts deliveries of one message.

The [repository config](config.md) sets a top-level `deadLetter` as the default for every workflow. A workflow can override it, or set `deadLetter: null` to disable it. A string is short form for `{subject: <string>}`.

## Subject

`octoba apply` adds each dead-letter subject to the stream. It does not remove dead-letter subjects from the stream. The dispatcher and work step credentials must allow publish access to the dead-letter subjects.

Several workflows may share a dead-letter subject. A dead-letter subject may also trigger another workflow. This is how a retry or alert workflow attaches to failures. `octoba apply` rejects a workflow whose dead-letter subject matches one of its own subject patterns.

## Envelope

A dead letter carries a JSON envelope:

```json
{
  "failure": {
    "phase": "work",
    "workflow": "orders-created",
    "attempt": 3,
    "error": "command exited with code 1",
    "time": "2026-12-02T13:19:00Z"
  },
  "message": {
    "stream": "octoba",
    "sequence": 42,
    "subject": "orders.created",
    "headers": {"content-type": ["application/json"]},
    "body": {"order": 123}
  }
}
```

`failure` holds the failure values:

* `phase` — `dispatch` or `work`
* `workflow` — The configured workflow name
* `attempt` — The failed attempt, starting at 1
* `error` — The failure text
* `time` — The failure time in RFC 3339

`message` holds the source message. `message.headers` holds the source NATS headers with `Nats-*` headers removed. `message.body` holds the source JSON body.

Octoba publishes a header-only failure when it cannot fetch the source message, the body is not JSON, or the envelope does not fit the NATS payload limit. The header-only failure has no body.

The NATS headers of the dead letter carry the same failure and source values with an `Octoba-` prefix: `Octoba-Phase`, `Octoba-Workflow`, `Octoba-Attempt`, `Octoba-Error`, `Octoba-Time`, `Octoba-Stream`, `Octoba-Sequence`, and `Octoba-Subject`. A header-only failure also sets `Octoba-Body-Missing: true`.

Octoba sets `Nats-Msg-Id` from the source stream, sequence, workflow name, and phase. A retry within the duplicate window does not publish a second dead letter.

## Dispatch

The dispatcher creates a Workflow for each matching workflow in the ConfigMap.

It retries the message for a workflow that has a dead letter until its `attempts` run out. It also stops at the [dispatch deadline](cluster-config.md#limits). It retries a workflow without a dead letter until the deadline. It measures the deadline from the source message timestamp. A dispatcher restart does not reset it.

It then publishes a dead letter for a workflow that has one and still has no Workflow. For a workflow without a dead letter, it records an abandoned workflow if the workflow still has no Workflow. It increments `octoba_dispatch_abandoned_total` with the workflow name. It acknowledges the message when every matching workflow is resolved.

A Workflow that already exists counts as created. A message delivered again does not create a second Workflow.

If the dead-letter publish fails, the dispatcher does not acknowledge the message. The stream delivers it again. It increments `octoba_dead_letter_failed_total` with the workflow name.

## Work

The WorkflowTemplate sets its retry limit from `attempts`. It passes the retry number and attempt limit to `octoba work`. The retry number starts at 0. A workflow without a dead letter runs the step once.

On a failure after it fetches the message, `octoba work` publishes the dead letter only on the last attempt. It then exits with a failure, so the Workflow shows the failure. Earlier attempts exit without publishing, and Argo retries the step.

If `octoba work` cannot fetch the source message, it publishes a header-only failure and exits with a failure. It does not wait for more attempts.

The command may run more than once before the dead letter. A dead letter does not undo outputs that the workflow already published. See [Work](work.md).

## Apply

`octoba apply` renders the dead-letter subject and attempts into the dispatcher ConfigMap and the work ConfigMap. It adds the subject to the stream. See [Commands](commands.md#octoba-apply).
