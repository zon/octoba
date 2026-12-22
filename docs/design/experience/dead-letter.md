# Dead Letter Design

How Octoba handles a workflow failure.

## Failure Points

A trigger message can fail in two places:

* Dispatch — the controller cannot create the Workflow. Octoba has not acknowledged the message.
* Work — the workflow command, input fetch, input validation, or output publish fails. Octoba has already acknowledged the message.

Dispatch publishes a dead letter when the dispatch attempts run out or the dispatch deadline passes. Work publishes one when its work attempts run out. It also publishes one when it cannot fetch the source message, the stream epoch differs, or the source body fails the input schema.

A [schedule](schedule.md) has no message and no dispatch. It has only the work phase.

## Config

A dead letter is an object:

```yaml
subject: string   # required
attempts: integer # default: 1, work only
```

`subject` names the NATS subject that receives the failure. It must be a literal subject. It cannot use input mapping. `attempts` is the number of work step tries before Octoba publishes the dead letter. It must be 1 or more.

The dispatch attempt limit comes from `limits.dispatchAttempts` in the [cluster config](cluster-config.md#limits). It applies to every trigger.

The [repository config](config.md) sets a top-level `deadLetter` as the default for every trigger and schedule. A workflow can override it, or set `deadLetter: null` to disable it. A string is short form for `{subject: <string>}`.

## Subject

The [controller](controller.md) adds each dead-letter subject to the stream. The shared credential must allow publish access to the dead-letter subjects. See [Cluster Config](cluster-config.md#stream) for the stream update and [Trust](cluster-config.md#trust) for the credential.

Several workflows may share a dead-letter subject. A dead-letter subject may also trigger another workflow. This is how a retry or alert workflow attaches to failures. Octoba rejects a trigger whose dead-letter subject matches one of its own subject patterns. A schedule has no subject patterns.

## Envelope

A trigger dead letter carries a JSON envelope:

```json
{
  "failure": {
    "phase": "work",
    "workflow": "orders-created",
    "namespace": "orders",
    "attempt": 3,
    "error": "command exited with code 1",
    "time": "2026-12-02T13:19:00Z"
  },
  "message": {
    "stream": "octoba",
    "epoch": "2026-12-02T12:00:00Z",
    "sequence": 42,
    "subject": "orders.created",
    "headers": {"content-type": ["application/json"]},
    "body": {"order": 123}
  }
}
```

`failure` holds the failure values:

* `phase` — `dispatch`, `input`, or `work`. Input failures (source fetch, stream epoch, or input schema) use `input`. Other work failures use `work`
* `workflow` — The configured workflow name
* `namespace` — The namespace the workflow runs in
* `attempt` — The failed attempt, starting at 1. For dispatch, it is the delivery count up to the dispatch attempt limit
* `error` — The failure text
* `time` — The failure time in RFC 3339

`message` holds the source message. `message.epoch` holds the stream creation time. `message.headers` holds the source NATS headers with `Nats-*` headers removed. `message.body` holds the source JSON body.

Octoba publishes a header-only failure when it cannot fetch the source message, the body is not JSON, the body fails the input schema, or the envelope does not fit the NATS payload limit. The header-only failure has no body.

The dead letter carries the same failure and source values in NATS headers with an `Octoba-` prefix:

* `Octoba-Phase`
* `Octoba-Workflow`
* `Octoba-Namespace`
* `Octoba-Attempt`
* `Octoba-Error`
* `Octoba-Time`
* `Octoba-Stream`
* `Octoba-Epoch`
* `Octoba-Sequence`
* `Octoba-Subject`

A header-only failure also sets `Octoba-Body-Missing: true`.

Octoba sets `Nats-Msg-Id` from the source stream, stream epoch, sequence, target namespace, workflow name, and phase. An input failure and a work failure for the same source message get different IDs. A retry within the duplicate window does not publish a second dead letter.

## Schedule

A schedule dead letter carries no `message` object. It adds `schedule` and `run` to `failure`:

```json
{
  "failure": {
    "phase": "work",
    "workflow": "weekday-report",
    "namespace": "orders",
    "attempt": 2,
    "error": "command exited with code 1",
    "time": "2026-12-02T13:19:00Z",
    "schedule": "0 9 * * 1-5",
    "run": "weekday-report-4k2p9"
  }
}
```

`run` is the Argo Workflow name. It is unique for each scheduled run.

A schedule dead letter sets the same `Octoba-Phase`, `Octoba-Workflow`, `Octoba-Namespace`, `Octoba-Attempt`, `Octoba-Error`, and `Octoba-Time` headers as a trigger dead letter. It adds `Octoba-Schedule` and `Octoba-Run`.

It sets no stream, epoch, sequence, or subject headers. It sets `Nats-Msg-Id` from the run name, target namespace, workflow name, and phase.

## Dispatch

The controller creates a Workflow for each matching trigger in the config.

It retries the message until the [dispatch attempts](cluster-config.md#limits) run out or the dispatch deadline passes. It measures the deadline from the source message timestamp. A controller restart does not reset the delivery count or the deadline.

A workflow becomes resolved when its Workflow exists, when the controller publishes its dead letter, or when the controller abandons it.

Once the dispatch attempts run out or the deadline passes, the controller stops creating Workflows. It publishes a dead letter for each unresolved workflow that has one. It records an abandoned workflow for each unresolved workflow without one. It increments `octoba_dispatch_abandoned_total` with the workflow name.

It acknowledges the message once every matching trigger resolves.

A Workflow that already exists counts as created. A consumer replacement resets the delivery count. See [Consumers](consumers.md#replace).

If the dead-letter publish fails, the controller does not acknowledge the message. The stream delivers it again. At the dispatch deadline, it acknowledges the message, records a dead-letter failure, and increments `octoba_dead_letter_failed_total` with the workflow name. The workflow does not resolve, and the controller logs the publish error. The stream keeps the source message.

## Work

The WorkflowTemplate sets its retry limit from `attempts`. The limit is one less than `attempts`, because Argo counts retries. It passes the retry number and attempt limit to `octoba work`. A workflow without a dead letter runs the step once.

On a failure after it fetches the message, `octoba work` publishes the dead letter only on the last attempt. It then exits with 1, so the Workflow shows the failure. Earlier attempts exit without publishing, and Argo retries the step.

If `octoba work` cannot fetch the source message, the epoch differs, or the source body fails the input schema, it publishes a header-only failure with phase `input` and exits with 3. The WorkflowTemplate does not retry exit code 3. A schedule step never fetches a source message and never exits with 3.

The command may run more than once before the dead letter. A dead letter does not undo outputs that the workflow already published. See [Work](work.md).

## Rendering

The [controller](controller.md) renders the dead-letter subject and attempts into the work ConfigMap. It adds the subject to the stream for triggers and schedules. See [Controller](controller.md#reconcile).
