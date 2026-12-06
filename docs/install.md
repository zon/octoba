# Install

How to install an Octoba release. See [Release](design/release.md) for the image, version, and pipeline. To upgrade an existing install, see [Upgrade](upgrade.md).

## Prerequisites

* A Kubernetes cluster with [Argo Workflows](design/argo.md).
* NATS 2.10 or later with JetStream and the stream described in [Cluster Config](design/cluster-config.md#stream).
* The NATS Secret described in [Cluster Config](design/cluster-config.md#secret).

## Steps

### 1. Install the CLI

```sh
go install github.com/zon/octoba/cmd/octoba@v1.2.3
octoba --version
```

Use a release tag in place of `v1.2.3`. See [Release Version](design/release.md#version) and [Version Command](design/commands.md#octoba---version).

### 2. Create the namespace, NATS Secret, and stream

```sh
kubectl create namespace octoba
kubectl apply -f nats-secret.yaml
```

The Secret must hold the keys for one auth method. See [Cluster Config](design/cluster-config.md#secret).

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: nats
  namespace: octoba
type: Opaque
stringData:
  username: octoba
  password: <password>
```

Create the stream named by `--nats-stream` with JetStream. It must use `limits` retention and cover the dispatch deadline. See [Cluster Config](design/cluster-config.md#stream).

### 3. Run `octoba bootstrap` with the image repository and release version

```sh
octoba bootstrap \
  --nats-url nats://nats.octoba.svc:4222 \
  --nats-secret nats \
  --nats-stream octoba \
  --image-repository ghcr.io/zon/octoba \
  --image-tag 1.2.3
```

Use the release version without `v` as the image tag. See [Release Image](design/release.md#image), [Release Version](design/release.md#version), [Bootstrap](design/commands.md#octoba-bootstrap), and [Cluster Config](design/cluster-config.md#connection).

### 4. Build each workflow image with the `octoba` binary

Add this line to each workflow image build:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

Use an image from the same major version as the cluster. See [Work Image](design/release.md#work-image) and [Work](design/work.md#step). Octoba does not check the image for the binary. A missing binary fails when the container starts.

### 5. Add `.octoba/*.yaml` to each repository and run `octoba apply`

Point each workflow image at the image from step 4.

```sh
octoba apply
```

The command uses the Git origin as the repository. Pass `--repo` to override it. See [Config Image](design/config.md#image), [Config Workflows](design/config.md#workflows), [Apply](design/commands.md#octoba-apply), and [Argo Workflows](design/argo.md#workflows).

### 6. Run `octoba webhooks` when the cluster receives GitHub webhooks

Create the TLS Secret and one Secret per repository, then run:

```sh
octoba webhooks webhooks.yaml \
  --image-repository ghcr.io/zon/octoba \
  --image-tag 1.2.3
```

Use the release version without `v` as the image tag. See [Webhooks Config TLS](design/webhooks-config.md#tls), [Webhooks Config Repos](design/webhooks-config.md#repos), [Webhook TLS](design/webhooks.md#tls), and [Webhooks Command](design/commands.md#octoba-webhooks-config).
