# Cluster Config Design

Cluster config sets values shared by every Octoba component in a cluster.

## File

`octoba bootstrap` creates the `cluster` ConfigMap and the shared resources in the Octoba namespace. The ConfigMap holds the cluster config under the `cluster.yaml` key.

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

`auth` records the authentication method. `octoba bootstrap` derives it from the Secret.

`tls` records the TLS setting. `octoba bootstrap` enables TLS when the Secret has `ca.crt`. The client verifies the server certificate with `ca.crt`.

See [Secret](#secret) for the required keys.

## Stream

`stream` names the JetStream stream that carries application messages. The cluster administrator creates it. `octoba bootstrap` writes it from `--nats-stream`. `octoba work` and the webhook gateway publish to it. The dispatcher consumes it.

The NATS server must be 2.10 or later. See [Consumers](consumers.md#filters).

A publisher waits only for the stream to store the message. It does not wait for a consumer or a Workflow. A message may have no consumer, and a consumer may fail after the publisher succeeds.

`octoba apply` adds missing workflow subject patterns, output subjects, and dead-letter subjects to the stream. `octoba webhooks` adds missing webhook subjects. They do not remove subjects. Another repository config may use the same subject or pattern, and the stream may hold subjects that Octoba does not manage. Both commands fail when the stream rejects a subject or pattern, including when another stream already captures it. The shared credential must allow stream updates.

`octoba apply` and `octoba webhooks` hold a Kubernetes Lease for the stream in the Octoba namespace while they update it. Its name is `octoba-stream-<hash>`, where the hash uses the stream name. They read the stream config under the lease, add their subjects, write the config, and release the lease. The lease makes commands that update the same stream run one at a time, so they cannot overwrite each other's subjects. A command waits for the lease and fails when it cannot acquire it in time. The lease expires when a command stops without releasing it. The command needs `create`, `get`, `update`, and `delete` on the lease.

The dispatcher uses the shared credential and needs consumer management. `octoba apply` and `octoba webhooks` need stream update. See [Consumers](consumers.md#permissions) and [Trust](#trust).

The stream must use `limits` retention. The dispatcher acknowledges a message before `octoba work` fetches it by sequence.

Octoba uses the stream creation time as the stream epoch. A recreated stream has a new epoch. See [Argo Workflows](argo.md#workflows) for the Workflow name and [Work](work.md) for the epoch check.

`max_age` must cover `limits.dispatchTimeout`, the longest Workflow start delay, the Workflow retries, and the longest consumer replay. `max_bytes` can remove messages before `max_age`. Size it for the dispatch deadline and the Workflow queue. `octoba bootstrap` checks the retention setting.

Set `duplicate_window` to cover the dispatch deadline, Workflow retries, and webhook retries. `octoba bootstrap` checks that it covers `dispatchTimeout` and does not exceed `max_age`. `octoba work` and the webhook gateway set `Nats-Msg-Id`.

## Limits

`limits` values use Kubernetes quantity units, except `dispatchTimeout` and `workflowTTL`, which use a duration, and `dispatchAttempts`, which is a count.

`limits.natsPayload` is the maximum NATS message payload for input and output messages. It defaults to the server's `max_payload`. Octoba uses the smaller value.

`limits.dispatchAttempts` is the number of message deliveries the dispatcher tries before it gives up on creating a Workflow. It defaults to 5. `octoba bootstrap` writes it from `--dispatch-attempts`. See [Dead Letter](dead-letter.md#dispatch).

`limits.dispatchTimeout` is the deadline for dispatch. It defaults to 1 hour. `octoba bootstrap` writes it from `--dispatch-timeout`. It must be less than the stream `max_age`. The dispatcher stops retrying a message at the deadline. See [Dead Letter](dead-letter.md#dispatch).

`limits.workflowTTL` is how long Octoba keeps a finished Workflow. It defaults to 168 hours. `octoba bootstrap` writes it from `--workflow-ttl`. A workflow `ttl` overrides it. See [Argo Workflows](argo.md#workflows).

## Secret

The cluster administrator creates the Secret and references it by name. Octoba never stores the Secret in a repository.

`octoba bootstrap` rejects a Secret with keys for more than one auth method. See [Connection](#connection) for the derived settings.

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

A Secret belongs to one namespace. `octoba apply` copies it into the namespace from the repository config. The copy name uses the [repository identifier](commands.md#octoba-apply) and the config name.

## Trust

Octoba uses one credential for the dispatcher, the webhook gateway, and every work step. It needs the union of their permissions: stream update, stream read and stream info, consumer management, and publish to the input, output, and dead-letter subjects.

The credential can read every message in the stream with `GetMsg`. It can publish to every subject it can reach. Every workflow receives a copy of the credential. Treat every workflow as trusted.

## Components

`octoba apply` validates that the required keys exist by name. It does not write secret values into resources other than the Secret copy.

`octoba bootstrap` renders the connection and limits into the dispatcher Deployment. `octoba webhooks` renders the connection into the webhook gateway Deployment. `octoba apply` renders the connection and limits into the work step environment and the WorkflowTemplate. The components do not read the cluster config at runtime. Rerun `octoba bootstrap`, `octoba apply`, or `octoba webhooks` after changing it.
