# Helm Design

The `octoba` Helm chart installs the shared Octoba resources. It expects its namespace and every repo namespace to exist. It never creates a namespace.

## Values

```yaml
repoNamespaces: [shop, billing]
nats:
  url: nats://nats.octoba.svc:4222 # required
  secret: nats                     # source Secret in the Octoba namespace
  auth: basic                      # basic | token | credential | nkey
  tls: true
  stream: octoba                   # required
limits:
  natsPayload: 1M                  # required
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 168h
image:
  repository: ghcr.io/zon/octoba
  tag: 1.2.3
certManager:
  enabled: auto                    # auto | true | false
  issuerRef:
    name: letsencrypt-prod
    kind: ClusterIssuer
    group: cert-manager.io
webhooks:
  enabled: false
  tls:
    secret: octoba-webhooks-tls
    dnsNames:
      - webhooks.example.com
  repos:
    - uri: github.com/zon/octoba
      events: [push]
      filters:
        require:
          - path: ref
            values: [refs/heads/main]
        reject:
          - path: sender.login
            values: ["dependabot[bot]"]
      secret: octoba-webhooks
```

The chart release namespace is the Octoba namespace. Every name in `repoNamespaces` must be an existing namespace that holds workflows. See [Config](config.md#workflows) for the repository `namespace` field. Installation fails when the chart namespace or a repo namespace does not exist.

`nats.secret` names the existing Secret in the Octoba namespace. The chart copies it into each repo namespace as described in [Secret](#secret).

## Resources

The chart creates these resources in the Octoba namespace:

| Resource | Name |
|---|---|
| ConfigMap | `cluster` |
| Deployment | `dispatcher` |
| ServiceAccount | `dispatcher` |
| RoleBinding | `dispatcher` |

It also creates the `dispatcher` and `workflow` ClusterRoles. They are cluster-scoped.

When `webhooks.enabled` is true, it also creates the `webhooks` ConfigMap, Deployment, and Service in the Octoba namespace. When it uses cert-manager, it also creates a webhook `Certificate`. See [Webhooks](#webhooks).

For every name in `repoNamespaces`, it creates:

| Resource | Name | Content |
|---|---|---|
| RoleBinding | `dispatcher` | Binds the dispatcher ClusterRole to the dispatcher ServiceAccount in the Octoba namespace |
| RoleBinding | `workflow` | Binds the workflow ClusterRole to the `default` ServiceAccount in the repo namespace |
| Secret | `octoba-nats` | Holds a copy of the source NATS Secret |

Helm labels these resources with `app.kubernetes.io/managed-by: Helm`. The [`octoba` commands](commands.md#octoba-apply) only change resources with `app.kubernetes.io/managed-by: Octoba`.

## Secret

The source Secret keeps its name, default `nats`, in the Octoba namespace. The chart reads it during install and upgrade and copies its data into each repo namespace under the name `octoba-nats`. One copy serves every repository and config in the namespace.

The chart refreshes the copy on install and upgrade. Run `helm upgrade` after rotating the source Secret.

The WorkflowTemplate mounts `octoba-nats`. See [Argo Workflows](argo.md#workflows).

## Webhooks

`webhooks.enabled` deploys the webhook gateway. It defaults to `false`.

The chart renders `webhooks.tls` and `webhooks.repos` into the `webhooks` ConfigMap under the `webhooks.yaml` key. It uses the `image` values for the gateway. See [Webhooks Config](webhooks-config.md).

The chart uses cert-manager for the webhook TLS Secret when it can. It creates a `Certificate` named by `webhooks.tls.secret` in the Octoba namespace and cert-manager writes and rotates that Secret. The `Certificate` uses `webhooks.tls.dnsNames` and `certManager.issuerRef`.

`certManager.enabled` controls this:

* `auto` — create the `Certificate` when the `cert-manager.io/v1` API exists, otherwise expect the Secret to exist. This is the default
* `true` — require cert-manager and create the `Certificate`
* `false` — never create a `Certificate` and expect the Secret to exist

The repo Secrets must always exist in the Octoba namespace. cert-manager manages the webhook TLS Secret only. The NATS Secret stays administrator-managed because it holds auth credentials and the server consumes it.

The chart does not add the webhook subjects to the stream. Run [`octoba webhooks`](commands.md#octoba-webhooks) after install or upgrade. It reads the `webhooks` ConfigMap.

## Ownership

The chart owns the resources it creates. [`octoba apply`](commands.md#octoba-apply) and [`octoba delete`](commands.md#octoba-delete) do not change them.

`octoba apply` creates the per-repo dispatcher ConfigMaps in the Octoba namespace and the WorkflowTemplates and work ConfigMaps in the repo namespaces. It requires the chart's `octoba-nats` Secret in each repo namespace. When a config lists `repos`, it also requires the `octoba-git` Secret in that repo namespace. It also requires each Secret a workflow mounts in that repo namespace. It fails when a repository targets a namespace outside `repoNamespaces`.

`octoba webhooks` adds the webhook subjects to the stream. It changes no Kubernetes resource. See [Commands](commands.md#octoba-webhooks).

## Not Managed

The chart does not create or change:

* Namespaces
* cert-manager and its CRDs
* The source NATS Secret, the stream, the cert-manager-owned webhook TLS Secret, or the repo Secrets
* The `octoba-git` Secrets
* The Secrets a repository config mounts
* The webhook subjects
* The per-repo dispatcher ConfigMaps and state ConfigMaps
* The WorkflowTemplates and work ConfigMaps
* The stream update lease

## Install

Create the Octoba namespace, the repo namespaces, the NATS Secret, and the stream first. Then run [`octoba bootstrap`](commands.md#octoba-bootstrap) to check the Secret and stream, and install the chart. Set `webhooks.enabled` when the cluster receives GitHub webhooks. See [Install](../install.md).

Upgrade with `helm upgrade`. The chart replaces its resources in place. See [Upgrade](../upgrade.md).
