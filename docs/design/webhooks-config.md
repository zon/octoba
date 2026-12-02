# Webhooks Config

Config controls what events the webhooks gateway will relay. Filtered events and unmatched repositories still result in a 202 response.

```yaml
tls:
  secret: string # required
repos:
- uri: string
  events: [string]
  secret: string # required
```

`tls.secret` is the name of an existing `kubernetes.io/tls` Secret in the Octoba namespace. The Secret holds `tls.crt` and `tls.key`. The gateway terminates TLS and serves HTTPS on port 8443. The Service exposes port 443. The certificate must be issued by a CA GitHub trusts and be valid for the public webhook hostname. TLS 1.2 or later. TLS terminates at the gateway, so an ingress in front of it must pass TLS through.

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

The TLS Secret is created by the operator and is never stored in a repository.

`uri` is the host and path of the repo. `github.com/zon/octoba` for example.

The gateway matches `uri` against the `repository.html_url` field in the payload. It normalizes both by removing the scheme and trailing slash, removing `.git`, and lowercasing. A request with no repository or no matching entry is not relayed and returns a 202 response. The match only selects the repo entry and its HMAC secret. The gateway verifies the signature before relaying.

`secret` is the name of an existing Secret in the Octoba namespace. The Secret holds the GitHub webhook secret under the `secret` key. The Secret is created by the operator and is never stored in a repository.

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

The gateway verifies the `X-Hub-Signature-256` header with HMAC-SHA256 over the raw request body. It compares signatures in constant time. Requests with a missing or invalid signature are rejected with a 401 response and are not relayed.
