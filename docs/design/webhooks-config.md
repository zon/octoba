# Webhooks Config Design

The webhooks config controls which events the webhook gateway publishes. The [Helm chart](helm.md#webhooks) renders it into the `webhooks` ConfigMap under the `webhooks.yaml` key when `webhooks.enabled` is true. The key holds the `tls.secret` and `repos` values without the `webhooks` wrapper.

```yaml
webhooks:
  tls:
    secret: string # required
  repos:
  - uri: string
    events: [string]
    secret: string # required
```

## TLS

`webhooks.tls.secret` names the `kubernetes.io/tls` Secret the gateway mounts. When the chart uses cert-manager, cert-manager creates and rotates this Secret from a `Certificate`. Otherwise the Secret must exist in the Octoba namespace and hold `tls.crt` and `tls.key`. See [Webhooks](webhooks.md#tls) for the TLS behavior.

`webhooks.tls.dnsNames` lists the certificate names. Set it to the public webhook hostname. The chart passes it to the `Certificate`.

`certManager.issuerRef` names the issuer for the `Certificate`. See [Helm](helm.md#webhooks) for `certManager.enabled`.

Without cert-manager, create the Secret:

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

`webhooks.repos[].uri` is the host and path of the repo, for example `github.com/zon/octoba`. The gateway matches it against `repository.html_url` in the payload. See [Webhooks](webhooks.md#request).

Each `uri` must contain a host and a path. Octoba normalizes it by removing the scheme and trailing slash, removing `.git`, and lowercasing. Two repos must not normalize to the same `uri`.

`webhooks.repos[].events` is an optional list. An empty `events` list matches every event. See [Webhooks](webhooks.md#request). Each event name must be a NATS subject token: non-empty, with no `.`, `*`, `>`, or whitespace. Octoba lowercases event names and removes repeats.

`webhooks.repos[].secret` names an existing Secret in the Octoba namespace. The Secret holds the GitHub webhook secret under the `secret` key. The cluster administrator creates this Secret and the TLS Secret. See [Cluster Config](cluster-config.md#secret) for the secret handling rule.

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
