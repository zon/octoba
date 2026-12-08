# Cluster Config Design

Cluster config sets values shared by every Octoba component in a cluster.

## File

The [Helm chart](helm.md) creates the `cluster` ConfigMap and the shared resources in the Octoba namespace. The ConfigMap holds the cluster config under the `cluster.yaml` key.

```yaml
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

## Connection

`url` holds one or more comma-separated NATS URLs.

`secret` names the Secret holding credentials and TLS files.

`auth` records the authentication method. Set it to the method the Secret supports.

`tls` records the TLS setting. Enable it when the Secret has `ca.crt`. The client verifies the server certificate with `ca.crt`.

[`octoba apply`](commands.md#octoba-apply), [`octoba delete`](commands.md#octoba-delete), and [`octoba webhooks`](commands.md#octoba-webhooks) accept `--nats-url` to override `url` for their own connection. They still use `url` from this config for the resources they write. A local user can port-forward the NATS Service and pass the forwarded URL when the configured URL is only reachable inside the cluster.

See [Secret](#secret) for the required keys.

## Stream

`stream` names the JetStream stream that carries application messages. The cluster administrator creates it. The chart records it from `nats.stream`. `octoba work` and the webhook gateway publish to it. The dispatcher consumes it.

The NATS server must be 2.10 or later. See [Consumers](consumers.md#filters).

A publisher waits only for the stream to store the message. It does not wait for a consumer or a Workflow. A message may have no consumer, and a consumer may fail after the publisher succeeds.

`octoba apply` adds missing workflow subject patterns, output subjects, and dead-letter subjects to the stream. `octoba webhooks` adds missing webhook subjects. They do not remove subjects. Another repository config may use the same subject or pattern, and the stream may hold subjects that Octoba does not manage. Both commands fail when the stream rejects a subject or pattern, including when another stream already captures it. The shared credential must allow stream updates.

`octoba apply` and `octoba webhooks` hold a Kubernetes Lease for the stream in the Octoba namespace while they update it. Its name is `octoba-stream-<hash>`, where the hash uses the stream name. They read the stream config under the lease, add their subjects, write the config, and release the lease.

The lease makes commands that update the same stream run one at a time, so they cannot overwrite each other's subjects. A command waits for the lease and fails when it cannot acquire it in time. The lease expires when a command stops without releasing it. The command needs `create`, `get`, `update`, and `delete` on the lease.

The dispatcher uses the shared credential and needs consumer management. `octoba apply` and `octoba webhooks` need stream update. See [Consumers](consumers.md#permissions) and [Trust](#trust).

The stream must use `limits` retention. The dispatcher acknowledges a message before `octoba work` fetches it by sequence.

Octoba uses the stream creation time as the stream epoch. A recreated stream has a new epoch. See [Argo Workflows](argo.md#workflows) for the Workflow name and [Work](work.md) for the epoch check.

`max_age` must cover `limits.dispatchTimeout`, the longest Workflow start delay, the Workflow retries, and the longest consumer replay. `max_bytes` can remove messages before `max_age`. Size it for the dispatch deadline and the Workflow queue. `octoba bootstrap` checks the retention setting.

Set `duplicate_window` to cover the dispatch deadline, Workflow retries, and webhook retries. `octoba bootstrap` checks that it covers `dispatchTimeout` and does not exceed `max_age`. `octoba work` and the webhook gateway set `Nats-Msg-Id`.

## Limits

`limits` values use Kubernetes quantity units, except `dispatchTimeout` and `workflowTTL`, which use a duration, and `dispatchAttempts`, which is a count.

`limits.natsPayload` is the maximum NATS message payload for input and output messages. It is required. Set it to the server's `max_payload` or lower.

`limits.dispatchAttempts` is the number of message deliveries the dispatcher tries before it gives up on creating a Workflow. It defaults to 5. The chart writes it from `limits.dispatchAttempts`. See [Dead Letter](dead-letter.md#dispatch).

`limits.dispatchTimeout` is the deadline for dispatch. It defaults to 1 hour. The chart writes it from `limits.dispatchTimeout`. It must be less than the stream `max_age`. The dispatcher stops retrying a message at the deadline. See [Dead Letter](dead-letter.md#dispatch).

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

Octoba uses one credential for the dispatcher, the webhook gateway, and every work step. It needs the union of their permissions:

* Stream update
* Stream read and stream info
* Consumer management
* Publish to the input, output, and dead-letter subjects

The credential can read every message in the stream with `GetMsg`. It can publish to every subject it can reach. Every workflow receives a copy of the credential. Treat every workflow as trusted.

## Components

The chart copies the Secret values into each repo namespace. Other resources reference the copy by name. `octoba apply` does not write NATS secret values. It writes the `octoba-git` Secret only when it fills missing git credentials. It writes the OpenCode Secret when any workflow has an effective model. See [Repos](config.md#repos) and [OpenCode](opencode.md).

The [Helm chart](helm.md) renders the connection and limits into the dispatcher Deployment. When `webhooks.enabled` is true, it renders the connection into the webhook gateway Deployment. `octoba apply` renders the connection and limits into the work step environment and the WorkflowTemplate. The components do not read the cluster config at runtime. Rerun `helm upgrade` or `octoba apply` after changing it.
