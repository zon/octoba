# Webhooks Design

How the webhook gateway turns GitHub webhooks into stream messages.

## Gateway

The [Helm chart](helm.md#webhooks) deploys one gateway for the cluster when `webhooks.enabled` is true. It publishes to the stream that `nats.stream` names in the [cluster config](cluster-config.md#stream). The [controller](controller.md) consumes the messages directly. See [Consumers](consumers.md).

## Command

[`octoba gateway`](commands.md#octoba-gateway) runs the gateway. The chart-created Deployment reads the [webhooks config](webhooks-config.md) at `/etc/octoba/webhooks.yaml` and the [routes](#routing) at `/etc/octoba/routes.yaml`. It reads the NATS credential at `/etc/octoba/nats`, the TLS Secret at `/etc/octoba/tls`, and the repo Secrets at `/etc/octoba/repos/<secret>`. It reads the NATS connection and payload limit from the environment.

## TLS

The chart creates a cert-manager `Certificate` for the webhook TLS Secret when cert-manager is available. Otherwise the cluster administrator creates the Secret. See [Helm](helm.md#webhooks).

The gateway terminates TLS on port 8443, and the Service exposes port 443. It requires TLS 1.2 or later. It terminates TLS itself, so an ingress in front of it must pass TLS through. The certificate must come from a CA GitHub trusts and match the public webhook hostname. The gateway reloads the certificate when the mounted files change. See [Webhooks Config](webhooks-config.md#tls) for the Secret.

## Routing

A repository config lists webhooks. Each webhook has events, filters, and a target subject. See [Config Webhooks](config.md#webhooks). The config's `octoba.io/repo` annotation names the GitHub repository.

The [controller](controller.md#webhooks) validates the webhooks for every config. It writes the routes to the `webhook-routes` ConfigMap in the Octoba namespace under the `routes.yaml` key. The chart creates the ConfigMap empty so the gateway starts before the first config. A route holds the normalized repository URI and the webhook list for that repository. The gateway reloads the routes when the mounted file changes.

The gateway finds the repository secret in the [webhooks config](webhooks-config.md#repos). It uses the routes for the same normalized repository URI. It ignores routes for a repository with no webhook config entry.

## Subjects

A webhook subject comes from the repository config. The [controller](controller.md#webhooks) adds every webhook subject to the stream. The chart does not add subjects.

Several webhooks may target different subjects for one repository. One event may match several webhooks. The gateway publishes one message to every matching subject. See [Request](#request).

## Request

The gateway accepts `POST` only. It returns 405 for another method.

The gateway rejects a body larger than `limits.natsPayload` with a 413 response before it parses it. It returns 500 and logs the failure when it cannot read the body.

It parses the body as JSON and reads `repository.html_url`. It returns 400 and logs the failure when the body is not JSON or the URL is invalid.

It matches the payload's `repository.html_url` against each repo `uri` in the [webhooks config](webhooks-config.md). It normalizes both as [Webhooks Config](webhooks-config.md#repos) describes. The match selects the HMAC secret. It returns 202 for a request with no matching entry. It does not publish the request.

It verifies the `X-Hub-Signature-256` header with HMAC-SHA256 over the raw request body. It compares signatures in constant time. It reloads the repo secrets when the mounted files change. It returns 401 for a missing or invalid signature and does not publish the request.

It then selects the routes for the normalized repository URI. For each webhook route, it checks `X-GitHub-Event` against `events` and applies the filters to the JSON body. An empty `events` list matches every event. An omitted or empty `filters` object matches every event. Each matching webhook adds its subject to the publish list. It returns 202 and publishes nothing when no route matches or no webhook matches the event and filters. See [Config Webhooks](config.md#webhooks) for the filter rules.

For each target subject, it publishes the raw payload. It writes the payload as the NATS body. It copies five `X-GitHub-*` headers: `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, and `X-GitHub-Hook-Installation-Target-Type`. It also copies `Content-Type` and `User-Agent`. It drops all other headers. It sets `Nats-Msg-Id` from `X-GitHub-Delivery` and the target subject. One delivery can publish to several subjects, and a redelivery within the stream duplicate window does not queue a second message for the same subject. A request without `X-GitHub-Delivery` publishes without `Nats-Msg-Id`.

It waits for the stream to store every message, then returns 202. It returns 503 when the stream does not store every message, including when the NATS connection is down. A retry after a partial failure skips the subjects that already have the message when the delivery header is present. See [NATS Connection](nats-connection.md#gateway-readiness) for readiness during an outage.

## Trust

The gateway uses the shared NATS credential. See [Trust](cluster-config.md#trust).
