# Helm Design

The `octoba` Helm chart installs the shared Octoba resources. It expects its namespace and every repo namespace to exist. It never creates a namespace.

## Values

```yaml
repoNamespaces: [shop, billing]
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

The chart also sets `repoNamespaces`, `nats`, and `limits` from the fields in [Cluster Config](cluster-config.md#file). It writes them into the `cluster` ConfigMap.

The chart release namespace is the Octoba namespace. Every name in `repoNamespaces` must be an existing namespace that holds workflows. See [Config](config.md) for the repository `namespace` field. Installation fails when the chart namespace or a repo namespace does not exist.

`nats.secret` names the existing Secret in the Octoba namespace. The chart copies it into each repo namespace as described in [Secret](#secret).

## Resources

The chart creates these cluster-scoped resources:

| Resource | Name |
|---|---|
| CustomResourceDefinition | `octobaconfigs.octoba.io` |
| ClusterRole | `controller` |
| ClusterRole | `controller-configs` |
| ClusterRoleBinding | `controller-configs` |
| ClusterRole | `workflow` |

It creates these resources in the Octoba namespace:

| Resource | Name |
|---|---|
| ConfigMap | `cluster` |
| Deployment | `controller` |
| ServiceAccount | `controller` |
| RoleBinding | `controller` |

When `webhooks.enabled` is true, it also creates the `webhooks` ConfigMap, Deployment, and Service in the Octoba namespace. When it uses cert-manager, it also creates a webhook `Certificate`. See [Webhooks](#webhooks).

For every name in `repoNamespaces`, it creates:

| Resource | Name | Content |
|---|---|---|
| RoleBinding | `controller` | Binds the controller ClusterRole to the controller ServiceAccount in the Octoba namespace |
| RoleBinding | `workflow` | Binds the workflow ClusterRole to the `default` ServiceAccount in the repo namespace |
| Secret | `octoba-nats` | Holds a copy of the source NATS Secret |

The `controller-configs` ClusterRole lets the controller read `OctobaConfig` resources, update their finalizers, and update their status in every namespace. It also lets the controller read the `cronworkflows.argoproj.io` CustomResourceDefinition. Its ClusterRoleBinding lets one watch cover every repo namespace. The `controller` ClusterRole keeps the namespace-scoped permissions for workloads, ConfigMaps, Secrets, and RoleBindings.

Helm labels these resources with `app.kubernetes.io/managed-by: Helm`. [`octoba apply`](commands.md#octoba-apply) and the controller manage only resources with `app.kubernetes.io/managed-by: Octoba`.

## CRD

The chart installs the `OctobaConfig` CRD from a template with `helm.sh/resource-policy: keep`. The CRD is `v1alpha1` and has no conversion. It holds the trigger and schedule lists. See [OctobaConfig](octoba-config.md#alpha).

The chart does not use the `crds/` directory, because Helm installs that directory once and does not upgrade it. `helm upgrade` updates the CRD schema. Removing the release keeps the CRD and its resources.

The CRD must exist before the controller starts and before `octoba apply` writes a config.

## Secret

The source Secret keeps its name, default `nats`, in the Octoba namespace. The chart reads it during install and upgrade and copies its data into each repo namespace under the name `octoba-nats`. One copy serves every repository and config in the namespace.

The chart refreshes the copy on install and upgrade. Run `helm upgrade` after rotating the source Secret.

When the chart cannot read the source Secret, it omits the `octoba-nats` Secrets instead of rendering empty data. This keeps a render without a cluster client, such as `helm template`, from overwriting existing copies. In a cluster, a missing source Secret fails the render.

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

The controller watches the `webhooks` ConfigMap and adds its subjects to the stream. See [Webhooks](webhooks.md#subjects).

## Ownership

The chart owns the resources it creates. [`octoba apply`](commands.md#octoba-apply) and [`octoba delete`](commands.md#octoba-delete) do not change them.

The chart does not create or change:

* Namespaces
* cert-manager and its CRDs
* The source NATS Secret, the stream, the cert-manager-owned webhook TLS Secret, or the repo Secrets
* The `octoba-git` Secrets
* The Secrets a repository config mounts
* The OpenCode Secrets
* The `OctobaConfig` resources
* The webhook subjects
* The WorkflowTemplates, work ConfigMaps, consumers, and CronWorkflows
* The stream update lease

[`octoba apply`](commands.md#octoba-apply) creates the `OctobaConfig` in the repo namespace and the OpenCode Secret when any trigger or schedule has an effective model. It fails when a repository targets a namespace outside `repoNamespaces`.

The [controller](controller.md) creates the WorkflowTemplates, work ConfigMaps, CronWorkflows, and consumers. It owns them through the `OctobaConfig` ownerReference. See [Schedule](schedule.md).

## Install

Create the Octoba namespace, the repo namespaces, the NATS Secret, and the stream first. Then run [`octoba bootstrap`](commands.md#octoba-bootstrap) to check the Secret and stream, and install the chart. Set `webhooks.enabled` when the cluster receives GitHub webhooks. See [Install](../install.md).

Install the CRD before the controller and before `octoba apply`. The chart does both.

Upgrade with `helm upgrade` before re-applying repository configs. The chart replaces its resources in place. See [Upgrade](../upgrade.md).
