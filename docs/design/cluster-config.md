# Cluster Config Design

Cluster config sets values shared by every Octoba component in a cluster.

## File

The [Helm chart](helm.md) creates the `cluster` ConfigMap and the shared resources in the Octoba namespace. The ConfigMap holds the cluster config under the `cluster.yaml` key.

```yaml
repoNamespaces: [shop, billing] # namespaces the controller watches
nats:
  url: nats://nats.octoba.svc:4222 # required
  secret: nats                     # default: nats
  auth: basic                      # basic | token | credential | nkey
  tls: true
  stream: octoba                   # required
limits:
  natsPayload: 1M
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 168h
```

`repoNamespaces` lists the namespaces that hold repository configs. The chart writes it from its `repoNamespaces` value. The [controller](controller.md) watches `OctobaConfig` resources across the cluster and keeps only these namespaces. It applies a change to the list without a restart. [`octoba apply`](commands.md#octoba-apply) rejects a config whose `namespace` is not in the list.

## Connection

`url` holds one or more comma-separated NATS URLs.

`secret` names the Secret holding credentials and TLS files.

`auth` records the authentication method. Set it to the method the Secret supports.

`tls` records the TLS setting. Enable it when the Secret has `ca.crt`. The client verifies the server certificate with `ca.crt`.

[`octoba bootstrap`](commands.md#octoba-bootstrap) accepts `--nats-url` to override `url` for its own connection. The [controller](controller.md) reads its connection from the environment the chart renders. [`octoba apply`](commands.md#octoba-apply) and [`octoba delete`](commands.md#octoba-delete) do not connect to NATS.

See [Secret](#secret) for the required keys. See [NATS Connection](nats-connection.md) for startup, reconnect, and loss behavior.

## Stream

`stream` names the JetStream stream that carries application messages. The cluster administrator creates it. The chart records it from `nats.stream`. `octoba work` and the webhook gateway publish to it. The [controller](controller.md) consumes it.

The NATS server must be 2.10 or later. See [Consumers](consumers.md#filters).

A publisher waits only for the stream to store the message. It does not wait for a consumer or a Workflow. A message may have no consumer, and a consumer may fail after the publisher succeeds.

The [controller](controller.md) adds missing trigger subject patterns, trigger output subjects, trigger dead-letter subjects, schedule output subjects, schedule dead-letter subjects, and configured webhook subjects to the stream. It does not remove subjects. Another repository config may use the same subject or pattern, and the stream may hold subjects that Octoba does not manage. The controller sets `Ready=False` on the config when the stream rejects a subject or pattern, including when another stream already captures it. The shared credential must allow stream updates.

The controller holds a Kubernetes Lease for the stream in the Octoba namespace while it updates it. Its name is `octoba-stream-<hash>`, where the hash uses the stream name. It reads the stream config under the lease, adds its subjects, writes the config, and releases the lease.

The lease makes stream updates run one at a time, so they cannot overwrite each other's subjects. The controller waits for the lease and retries when it cannot acquire it in time. The lease expires when the controller stops without releasing it. The controller needs `create`, `get`, `update`, and `delete` on the lease.

The controller uses the shared credential. It needs stream update, stream read, consumer management, and dead-letter publish. See [Consumers](consumers.md#permissions) and [Trust](#trust).

The stream must use `limits` retention. The controller acknowledges a message before `octoba work` fetches it by sequence.

Octoba uses the stream creation time as the stream epoch. A recreated stream has a new epoch. See [Argo Workflows](argo.md#workflows) for the Workflow name and [Work](work.md) for the epoch check.

`max_age` must cover `limits.dispatchTimeout`, the longest Workflow start delay, the Workflow retries, and the longest consumer replay. `max_bytes` can remove messages before `max_age`. Size it for the dispatch deadline and the Workflow queue. `octoba bootstrap` checks the retention setting.

Set `duplicate_window` to cover the dispatch deadline, Workflow retries, and webhook retries. `octoba bootstrap` checks that it covers `dispatchTimeout` and does not exceed `max_age`. `octoba work` and the webhook gateway set `Nats-Msg-Id`. The gateway includes the target subject in the ID so one delivery can publish to several subjects.

## Limits

`limits` values use Kubernetes quantity units, except `dispatchTimeout` and `workflowTTL`, which use a duration, and `dispatchAttempts`, which is a count.

`limits.natsPayload` is the maximum NATS message payload for input and output messages. Octoba requires it. Set it to the server's `max_payload` or lower.

`limits.dispatchAttempts` is the number of message deliveries the controller tries before it gives up on creating a Workflow. It defaults to 5. The chart writes it from `limits.dispatchAttempts`. See [Dead Letter](dead-letter.md#dispatch).

`limits.dispatchTimeout` is the deadline for dispatch. It defaults to 1 hour. The chart writes it from `limits.dispatchTimeout`. It must be less than the stream `max_age`. The controller stops retrying a message at the deadline. See [Dead Letter](dead-letter.md#dispatch).

`limits.workflowTTL` is how long Octoba keeps a finished Workflow. It defaults to 168 hours. The chart writes it from `limits.workflowTTL`. A workflow `ttl` overrides it. See [Argo Workflows](argo.md#workflows).

## Secret

The cluster administrator creates the Secret and references it by name. Octoba never stores the Secret in a repository.

`octoba bootstrap` rejects a Secret with keys for more than one auth method. See [Connection](#connection) for the connection settings.

| Auth | Required keys |
|---|---|
| `basic` | `username`, `password` |
| `token` | `token` |
| `credential` | `creds` |
| `nkey` | `nkey` |

`tls: true` requires `ca.crt`. Mutual TLS also requires `tls.crt` and `tls.key`.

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
  ca.crt: |
    -----BEGIN CERTIFICATE-----
    ...
```

A Secret belongs to one namespace. The chart copies the source Secret into each repo namespace under the name `octoba-nats`. See [Helm](helm.md#secret) for the copy.

## Trust

Octoba uses one credential for the controller, the webhook gateway, and every work step. It needs the union of their permissions:

* Stream update
* Stream read and stream info
* Consumer management
* Publish to the input, output, and dead-letter subjects

The credential can read every message in the stream with `GetMsg`. It can publish to every subject it can reach. Every workflow receives a copy of the credential. Treat every workflow as trusted.

## Components

The chart copies the Secret values into each repo namespace. Other resources reference the copy by name. `octoba apply` does not write NATS secret values. It writes the `octoba-git` Secret only when it fills missing git credentials. It writes the OpenCode Secret when any trigger or schedule has an effective model. See [Repos](config.md#repos) and [OpenCode](opencode.md).

The [Helm chart](helm.md) renders the connection and limits into the controller Deployment. When `webhooks.enabled` is true, it renders the connection into the webhook gateway Deployment. The [controller](controller.md) renders the connection and limits into the work step environment and the WorkflowTemplate. It watches the cluster config and re-renders when it changes. Rerun `octoba apply` after changing a repository config.
