# Webhooks Config Design

Config controls which events the webhook gateway publishes.

```yaml
tls:
  secret: string # required
repos:
- uri: string
  events: [string]
  secret: string # required
```

## TLS

`tls.secret` names an existing `kubernetes.io/tls` Secret in the Octoba namespace. The Secret holds `tls.crt` and `tls.key`. See [Webhooks](webhooks.md#tls) for the TLS behavior.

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

## Repos

`uri` is the host and path of the repo, for example `github.com/zon/octoba`. The gateway matches it against `repository.html_url` in the payload. See [Webhooks](webhooks.md#request).

`uri` must contain a host and a path. Octoba normalizes it by removing the scheme and trailing slash, removing `.git`, and lowercasing. Two repos must not normalize to the same `uri`.

An empty `events` list matches every event. See [Webhooks](webhooks.md#request). Each event name must be a NATS subject token: non-empty, with no `.`, `*`, `>`, or whitespace. Octoba lowercases event names and removes repeats.

`secret` names an existing Secret in the Octoba namespace. The Secret holds the GitHub webhook secret under the `secret` key. The cluster administrator creates this Secret and the TLS Secret. See [Cluster Config](cluster-config.md#secret) for the secret handling rule.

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
