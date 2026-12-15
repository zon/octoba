# Webhooks Design

How the webhook gateway turns GitHub webhooks into stream messages.

## Gateway

The [Helm chart](helm.md#webhooks) deploys one gateway for the cluster when `webhooks.enabled` is true. It publishes to the stream named by `nats.stream` in the [cluster config](cluster-config.md#stream). The [controller](controller.md) consumes the messages directly. See [Consumers](consumers.md).

## Command

[`octoba gateway`](commands.md#octoba-gateway) runs the gateway. The chart-created Deployment reads the [webhooks config](webhooks-config.md) at `/etc/octoba/webhooks.yaml`, the NATS credential at `/etc/octoba/nats`, the TLS Secret at `/etc/octoba/tls`, and the repo Secrets at `/etc/octoba/repos/<secret>`. It reads the NATS connection and payload limit from the environment.

## TLS

The chart creates a cert-manager `Certificate` for the webhook TLS Secret when cert-manager is available. Otherwise the cluster administrator creates the Secret. See [Helm](helm.md#webhooks).

The gateway terminates TLS on port 8443, and the Service exposes port 443. It requires TLS 1.2 or later. It terminates TLS itself, so an ingress in front of it must pass TLS through. The certificate must come from a CA GitHub trusts and match the public webhook hostname. The gateway reloads the certificate when the mounted files change. See [Webhooks Config](webhooks-config.md#tls) for the Secret.

## Subjects

The subject for a repo and event is `github.<path>.<event>`. `<path>` is the repo `uri` without its host: the part after the first `/`, normalized as in [Request](#request), with `/` kept and other characters that need it percent-encoded so it stays one subject token. A `.` becomes `%2E`, so `zon/v1.0` becomes `zon/v1%2E0`. A push event from the `zon/octoba` repo goes to the `github.zon/octoba.push` subject.

The [controller](controller.md) watches the `webhooks` ConfigMap and adds each repo and event subject to the stream. When a repo `events` list is empty, it adds `github.<path>.>` so the stream accepts any event. Filters do not change the subjects. The chart does not add subjects.

## Request

The gateway accepts `POST` only. It returns 405 for another method.

The gateway rejects a body larger than `limits.natsPayload` with a 413 response before it parses it. It returns 500 and logs the failure when reading the body fails otherwise.

It parses the body as JSON and reads `repository.html_url`. It returns 400 and logs the failure when the body is not JSON or the URL is invalid.

It matches the payload's `repository.html_url` against each repo `uri`. It normalizes both by removing the scheme and trailing slash, removing `.git`, and lowercasing. The match selects only the repo entry and its HMAC secret. It returns 202 for a request with no matching entry. It does not publish the request.

It verifies the `X-Hub-Signature-256` header with HMAC-SHA256 over the raw request body. It compares signatures in constant time. It reloads the repo secrets when the mounted files change. It returns 401 for a missing or invalid signature and does not publish the request.

It filters events by `X-GitHub-Event` and the repo `events` list. An empty list matches every event. It returns 202 for a request without `X-GitHub-Event` and for an event the list filters out. It does not publish either.

It then applies the repo `filters` to the JSON body. It returns 202 for an event that fails a filter and does not publish it. See [Webhooks Config](webhooks-config.md#filters) for the filter rules.

It publishes the payload to the subject for the repo and event. It writes the payload as the NATS body. It copies five `X-GitHub-*` headers: `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, and `X-GitHub-Hook-Installation-Target-Type`. It also copies `Content-Type` and `User-Agent`. It drops all other headers. It sets `Nats-Msg-Id` from `X-GitHub-Delivery`, so a manual redelivery within the stream duplicate window does not queue a second message. A request without `X-GitHub-Delivery` publishes without `Nats-Msg-Id`.

It waits for the stream to store the message, then returns 202. It returns 503 when the stream does not store it, including when the NATS connection is down. See [NATS Connection](nats-connection.md#gateway-readiness) for readiness during an outage.

## Trust

The gateway uses the shared NATS credential. See [Trust](cluster-config.md#trust).
