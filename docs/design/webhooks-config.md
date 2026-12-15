# Webhooks Config Design

The webhooks config controls which events the webhook gateway publishes. The [Helm chart](helm.md#webhooks) renders it into the `webhooks` ConfigMap under the `webhooks.yaml` key when `webhooks.enabled` is true. The key holds the `tls.secret` and `repos` values without the `webhooks` wrapper.

```yaml
webhooks:
  tls:
    secret: string # required
  repos:
  - uri: string
    events: [string]
    filters:
      require:
      - path: string
        values: [string]
      reject:
      - path: string
        values: [string]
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

`webhooks.repos[].events` is an optional list. An empty `events` list matches every event. See [Webhooks](webhooks.md#request). Each event name must be a NATS subject token: non-empty, with no `.`, `*`, `>`, or whitespace. Octoba lowercases event names and removes repeats.

`webhooks.repos[].filters` is an optional filter object. It filters events by properties in the JSON payload. An empty or omitted object matches every event. See [Filters](#filters).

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

## Filters

`webhooks.repos[].filters` filters events by properties in the JSON payload. It is an optional object with `require` and `reject` lists. Every `require` entry must match and every `reject` entry must not match for the gateway to publish the event. An empty or omitted object passes every event. An empty list adds no condition.

```yaml
filters:
  require:
  - path: ref
    values: [refs/heads/main]
  reject:
  - path: sender.login
    values: ["dependabot[bot]"]
```

`path` is a dot-separated path of object keys, for example `ref`, `sender.login`, or `pull_request.base.ref`. A path must be non-empty and must not have an empty segment. A path through an array does not match. Filters read the JSON body only. They do not read request headers.

`values` lists the values to compare with the property. A filter requires at least one value. Each value must be a non-empty string. The comparison is exact and case-sensitive.

A property matches when it is a string equal to one of the values. A missing property or a property that is not a string does not match.

A `require` entry passes when the property matches. A `reject` entry passes when the property does not match.

Filters apply to every event in `events`. With `events: [push]`, the example publishes only pushes to `main` from every user except `dependabot[bot]`. A repo with an empty `events` list makes the controller add `github.<path>.>` to the stream and the gateway publishes only matching events. Filters do not add subjects. See [Webhooks](webhooks.md#subjects).

The chart and the [controller](controller.md) reject a filter entry without `path` or `values`. They also reject an empty path, an empty path segment, and an empty value.
