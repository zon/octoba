# Install

How to install an Octoba release. See [Release](design/experience/release.md) for the image, version, and pipeline. To upgrade an existing install, see [Upgrade](upgrade.md).

## Prerequisites

* A Kubernetes cluster with [Argo Workflows](design/experience/argo.md).
* NATS 2.15.4 or later with JetStream and the stream described in [Cluster Config](design/experience/cluster-config.md#stream).
* The NATS Secret described in [Cluster Config](design/experience/cluster-config.md#secret).

## Steps

### 1. Install the CLI

```sh
go install github.com/zon/octoba/cmd/octoba@v1.2.3
octoba --version
```

Use a release tag in place of `v1.2.3`. See [Release Version](design/experience/release.md#version) and [Version Command](design/experience/commands.md#octoba---version).

### 2. Create the namespaces, NATS Secret, and stream

The [Helm chart](design/experience/helm.md) does not create namespaces. Create the Octoba namespace and one namespace for each repository:

```sh
kubectl create namespace octoba
kubectl create namespace shop
kubectl create namespace billing
```

List the same namespaces in the chart values in step 4.

```sh
kubectl apply -f nats-secret.yaml
```

The Secret must hold the keys for one auth method. See [Cluster Config](design/experience/cluster-config.md#secret).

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

Create the stream named by `nats.stream` with JetStream. It must use `limits` retention and cover the dispatch deadline. See [Cluster Config](design/experience/cluster-config.md#stream).

### 3. Check the cluster

```sh
octoba bootstrap \
  --nats-url nats://nats.octoba.svc:4222 \
  --nats-secret nats \
  --nats-stream octoba
```

The command checks the Secret and stream. It changes no resources. See [Bootstrap](design/experience/commands.md#octoba-bootstrap) and [Cluster Config](design/experience/cluster-config.md#connection).

### 4. Install the Helm chart first

Install the chart before you apply a repository config. It installs the `OctobaConfig` CRD and the controller that apply needs.

Create `values.yaml`:

```yaml
repoNamespaces: [shop, billing]
nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: basic
  tls: false
  stream: octoba
limits:
  natsPayload: 1M
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 168h
image:
  repository: ghcr.io/zon/octoba
  tag: 1.2.3
```

Set `nats.auth` and `nats.tls` from the Secret. List every repository namespace in `repoNamespaces`. Set `octobaNamespace` in each repository config to the chart's release namespace.

Install the chart in the Octoba namespace:

```sh
helm install octoba oci://ghcr.io/zon/charts/octoba \
  --version 1.2.3 \
  --namespace octoba \
  --values values.yaml
```

The chart expects the Octoba namespace and every `repoNamespaces` entry to exist. It installs the `OctobaConfig` CRD, the controller Deployment, the shared RBAC, and the per-namespace RoleBindings and `octoba-nats` Secret copies. See [Helm](design/experience/helm.md#resources).

Use the release version without `v` as the chart version and image tag. See [Release Image](design/experience/release.md#image) and [Release Version](design/experience/release.md#version).

### 5. Build each workflow image with the `octoba` binary

Add this line to each workflow image build:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

Install `git` and the [gh](https://cli.github.com/) CLI in the image. The work step uses `gh` for HTTPS Git auth.

Use an image from the same major version as the cluster. See [Work Image](design/experience/release.md#work-image) and [Work](design/experience/work.md#step). Octoba does not check the image for the binary or tools. A missing binary or tool fails when a workflow uses it.

### 6. Add `.octoba/config.yaml` to each repository and run `octoba apply`

Point each workflow image at the image from step 5. Run the command in every repository after the chart is installed.

```sh
octoba apply
```

The command uses the Git origin as the repository. Pass `--repo` to override it. It converts the config to an `OctobaConfig` and waits for the controller to report `Ready`. See [Config Image](design/experience/config.md#image), [Config Triggers](design/experience/config.md#triggers), [Apply](design/experience/commands.md#octoba-apply), and [Argo Workflows](design/experience/argo.md#workflows).

### 7. Enable webhooks when the cluster receives GitHub webhooks

Create one repo Secret per repository in the Octoba namespace with the GitHub webhook secret under the `secret` key. See [Webhooks Config](design/experience/webhooks-config.md#repos).

For TLS, use cert-manager when the cluster has it, or create the TLS Secret yourself.

With cert-manager, set `webhooks.enabled: true` and add the gateway config to `values.yaml`:

```yaml
certManager:
  enabled: true
  issuerRef:
    name: letsencrypt-prod
    kind: ClusterIssuer
webhooks:
  enabled: true
  tls:
    secret: octoba-webhooks-tls
    dnsNames:
      - webhooks.example.com
  repos:
    - uri: github.com/zon/octoba
      secret: octoba-webhooks
```

The chart creates a `Certificate` and cert-manager writes the TLS Secret. Wait for cert-manager to write the Secret before the next step. Use `certManager.enabled: auto` to create the `Certificate` only when cert-manager is present. Without cert-manager, create the TLS Secret and set `certManager.enabled: false`.

Upgrade the chart to deploy the gateway:

```sh
helm upgrade octoba oci://ghcr.io/zon/charts/octoba \
  --version 1.2.3 \
  --namespace octoba \
  --values values.yaml
```

Add a `webhooks` entry to the repository config:

```yaml
webhooks:
  github.zon/octoba.push:
    events: [push]
```

Run `octoba apply` in the repository. The controller adds the webhook subject to the stream and writes the route to the `webhook-routes` ConfigMap. The gateway reloads the route. Run `octoba apply` again after you change a webhook.

See [Config Webhooks](design/experience/config.md#webhooks), [Webhooks Config](design/experience/webhooks-config.md), [Webhook TLS](design/experience/webhooks.md#tls), [Webhooks](design/experience/webhooks.md#routing), and [Helm](design/experience/helm.md#webhooks).
