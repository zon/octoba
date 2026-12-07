# Upgrade

How to upgrade an Octoba release. See [Release](design/release.md#upgrade) for the upgrade rules.

## Steps

### 1. Install the new CLI

```sh
go install github.com/zon/octoba/cmd/octoba@v1.2.3
octoba --version
```

Use the new release tag in place of `v1.2.3`. See [Release Version](design/release.md#version) and [Version Command](design/commands.md#octoba---version).

### 2. Apply the repositories and update the shared resources

```sh
octoba apply
```

Upgrade the [Helm chart](design/helm.md) with the new release version:

```sh
helm upgrade octoba oci://ghcr.io/zon/octoba/charts/octoba \
  --version 1.2.3 \
  --namespace octoba \
  --values values.yaml
```

When the cluster receives GitHub webhooks and the chart has `webhooks.enabled: true`, add the webhook subjects:

```sh
octoba webhooks
```

Use the new release version without `v` as the chart version and image tag. See [Helm](design/helm.md), [Webhooks Command](design/commands.md#octoba-webhooks), and [Cluster Config](design/cluster-config.md#connection).

### 3. Rebuild work images for a new major version

When moving to a new major version, rebuild each workflow image with the new binary:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

Workflows already created keep the image they started with. See [Work Image](design/release.md#work-image) and [Work](design/work.md#step).

### 4. Delete nothing

The commands replace resources in place. Keep the namespace, Secrets, stream, and repositories. The new dispatcher processes messages already in the stream.

Keep the dispatcher and webhook gateway on the same version after the upgrade.

## Flag Changes

`octoba apply` no longer accepts `--image-repository` or `--image-tag`. Set the workflow image in `.octoba/*.yaml` with the [Config Image](design/config.md#image) fields. `octoba webhooks` no longer takes a config file or image flags. It reads the chart's `webhooks` ConfigMap. `octoba bootstrap` no longer takes image flags or changes resources. It checks the NATS Secret and stream.
