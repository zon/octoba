# Webhooks Design

How the webhook gateway turns GitHub webhooks into stream messages.

## Gateway

`octoba webhooks` deploys one gateway for the cluster. It publishes to the stream named by `nats.stream` in the [cluster config](cluster-config.md#stream). The dispatcher consumes the messages directly. See [Consumers](consumers.md).

## TLS

The gateway terminates TLS on port 8443, and the Service exposes port 443. It requires TLS 1.2 or later. It terminates TLS itself, so an ingress in front of it must pass TLS through. The certificate must come from a CA GitHub trusts and match the public webhook hostname. The gateway reloads the certificate when the mounted files change. See [Webhooks Config](webhooks-config.md#tls) for the Secret.

## Request

The gateway rejects a body larger than `limits.natsPayload` with a 413 response before it parses it.

It matches the payload's `repository.html_url` against each repo `uri`. It normalizes both by removing the scheme and trailing slash, removing `.git`, and lowercasing. The match selects only the repo entry and its HMAC secret. A request with no repository or no matching entry returns 202 and is not published.

It verifies the `X-Hub-Signature-256` header with HMAC-SHA256 over the raw request body. It compares signatures in constant time. It reloads the repo secrets when the mounted files change. A request with a missing or invalid signature returns 401 and is not published.

It filters events by `X-GitHub-Event` and the repo `events` list. An empty list matches every event. A filtered event returns 202 and is not published.

It publishes the payload to the subject for the repo and event. A push event from the `zon/octoba` repo goes to the `github.zon/octoba.push` subject. It writes the payload as the NATS body. It copies only `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, `X-GitHub-Hook-Installation-Target-Type`, `Content-Type`, and `User-Agent` as NATS headers. It drops all other headers. It sets `Nats-Msg-Id` from `X-GitHub-Delivery`, so a manual redelivery within the stream duplicate window does not queue a second message.

It waits for the stream to store the message, then returns 202. It returns 503 when the stream does not store it.

## Trust

The gateway uses the shared NATS credential. See [Trust](cluster-config.md#trust).
