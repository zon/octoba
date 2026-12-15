# Webhooks Config Design

The Helm webhooks config controls the webhook gateway TLS and repository authentication. The [Helm chart](helm.md#webhooks) renders it into the `webhooks` ConfigMap under the `webhooks.yaml` key when `webhooks.enabled` is true. The key holds the `tls.secret` and `repos` values without the `webhooks` wrapper.

Repository filters and target subjects live in the repository config. See [Config Webhooks](config.md#webhooks).

```yaml
webhooks:
  tls:
    secret: string # required
  repos:
  - uri: string
    secret: string # required
```

## TLS

`webhooks.tls.secret` names the `kubernetes.io/tls` Secret the gateway mounts. When the chart uses cert-manager, cert-manager creates and rotates this Secret from a `Certificate`. Otherwise the Secret must exist in the Octoba namespace and hold `tls.crt` and `tls.key`. See [Webhooks](webhooks.md#tls) for the TLS behavior.

`webhooks.tls.dnsNames` lists the certificate names. Set it to the public webhook hostname. The chart passes it to the `Certificate`. It must contain at least one name when the chart creates the `Certificate`.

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

`webhooks.repos[].secret` names an existing Secret in the Octoba namespace. It must be a valid Kubernetes Secret name. The Secret holds the GitHub webhook secret under the `secret` key. The cluster administrator creates this Secret and the TLS Secret. See [Cluster Config](cluster-config.md#secret) for the secret handling rule.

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

The gateway uses this repo entry to authenticate a request. It finds the filters and target subjects for the repo in the routes the [controller](controller.md#webhooks) generates from repository configs. See [Webhooks](webhooks.md#routing).
