# NATS Connection Design

How the gateway, controller, and work step start, lose, and recover their NATS connection.

## Components

The [gateway](webhooks.md), the [controller](controller.md), and [`octoba work`](work.md) each hold one NATS connection. The [cluster config](cluster-config.md#connection) sets the URL and credential for all three.

## Startup

The gateway and the controller wait for NATS when it is unreachable at startup. They retry until the connection opens or the process gets a termination signal. They do not exit. Each retry logs that the process is waiting for NATS.

A bad Secret, such as a missing key or an invalid credential, is not an outage. The process exits non-zero with the reason.

`octoba work` waits for NATS for up to 1 minute. It then exits with code 1, and the normal [work failure](work.md#failure) rules apply.

## Reconnect

After the connection opens, the gateway and the controller reconnect without a limit. They never give up and close the connection because NATS stayed down. `octoba work` reconnects for as long as its step runs.

Each disconnect and each reconnect logs one line. The log line names the process and the reason.

The controller reconciles every config after a reconnect. See [Controller](controller.md#watches).

## Permanent Loss

A connection can close for a reason that retries cannot fix, such as an authentication failure. The gateway and the controller then log the reason and exit non-zero. Kubernetes restarts the pod.

## Gateway Readiness

The gateway serves `GET /readyz` over plain HTTP on port 8081. It returns 200 while the NATS connection is open and 503 while it is not. The chart uses it as the Deployment readiness probe. It replaces the TCP check on port 8443.

While the gateway is not ready, Kubernetes removes it from the Service. GitHub then gets a connection failure and records the delivery as failed. A redelivery from the GitHub hook page recovers it.

A request that reaches the gateway while it cannot publish gets 503. See [Request](webhooks.md#request). The gateway never returns 202 for a message it did not store.

The gateway does not check readiness for filtered or ignored requests. It returns 202 for them as before.

## Controller Health

The controller has no readiness probe. It does not receive traffic. A controller without NATS keeps retrying and logs each attempt. See [Failure Isolation](controller.md#failure-isolation).

## Work Step

`octoba work` uses NATS to fetch the source message, publish outputs, and publish a dead letter. A NATS outage during the step fails it with a clear error. Argo retries the step. See [Dead Letter](dead-letter.md#work).

An output published before the outage stays published. A retry does not publish it twice. See [Output](work.md#output).
