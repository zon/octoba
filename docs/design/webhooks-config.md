# Webhooks Config Design

Config controls which events the webhook gateway publishes. Filtered events and unmatched repositories still return a 202 response.

```yaml
tls:
  secret: string # required
repos:
- uri: string
  events: [string]
  secret: string # required
```

`tls.secret` names an existing `kubernetes.io/tls` Secret in the Octoba namespace. The Secret holds `tls.crt` and `tls.key`. The gateway terminates TLS and serves HTTPS on port 8443. The Service exposes port 443. The certificate must come from a CA GitHub trusts and match the public webhook hostname. The gateway requires TLS 1.2 or later. It terminates TLS itself, so an ingress in front of it must pass TLS through. It reloads the certificate when the mounted files change.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: octoba-webhooks-tls
  namespace: octoba
type: kubernetes.io/tls
stringData:
  tls.crt: |
    ...
  tls.key: |
    ...
```

`uri` is the host and path of the repo, for example `github.com/zon/octoba`.

The gateway matches `uri` against the `repository.html_url` field in the payload. It normalizes both by removing the scheme and trailing slash, removing `.git`, and lowercasing. It does not publish a request with no repository or no matching entry and returns a 202 response. The match selects only the repo entry and its HMAC secret. The gateway verifies the signature before publishing.

An empty `events` list matches every event.

`secret` names an existing Secret in the Octoba namespace. The Secret holds the GitHub webhook secret under the `secret` key. The operator creates this Secret and the TLS Secret. Octoba never stores either in a repository. The gateway reloads the repo secrets when the mounted files change.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: octoba-webhooks
  namespace: octoba
type: Opaque
stringData:
  secret: <webhook-secret>
```

The gateway verifies the `X-Hub-Signature-256` header with HMAC-SHA256 over the raw request body. It compares signatures in constant time. It rejects requests with a missing or invalid signature with a 401 response and does not publish them. It rejects a body larger than `limits.natsPayload` with a 413 response before it parses it.
