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

Run `octoba bootstrap` with the new release image:

```sh
octoba bootstrap \
  --nats-url nats://nats.octoba.svc:4222 \
  --nats-secret nats \
  --nats-stream octoba \
  --image-repository ghcr.io/zon/octoba \
  --image-tag 1.2.3
```

When the cluster receives GitHub webhooks, run `octoba webhooks` with the same image:

```sh
octoba webhooks webhooks.yaml \
  --image-repository ghcr.io/zon/octoba \
  --image-tag 1.2.3
```

Use the new release version without `v` as the image tag. See [Bootstrap](design/commands.md#octoba-bootstrap), [Webhooks Command](design/commands.md#octoba-webhooks-config), and [Cluster Config](design/cluster-config.md#connection).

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

`octoba apply` no longer accepts `--image-repository` or `--image-tag`. Set the workflow image in `.octoba/*.yaml` with the [Config Image](design/config.md#image) fields. `octoba bootstrap` and `octoba webhooks` still require both flags.
