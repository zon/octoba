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
```

## Connection

`url` holds one or more comma-separated NATS URLs.

`secret` names the Secret holding credentials and TLS files.

`auth` selects the authentication method. Omit it when the server does not require authentication.

`tls` enables TLS. The client verifies the server certificate with `ca.crt`.

`octoba bootstrap` derives `auth` and `tls` from the Secret. See [Secret](#secret).

## Stream

`stream` names the JetStream stream that carries application messages. The operator creates it. `octoba bootstrap` writes it from `--nats-stream`. `octoba work` and the webhook gateway publish to it. The dispatcher consumes it.

A publisher waits only for the stream to store the message. It does not wait for a consumer or a Workflow. A message may have no consumer, and a consumer may fail after the publisher succeeds.

`octoba apply` adds missing workflow subject patterns, output subjects, and dead-letter subjects to the stream. `octoba webhooks` adds missing webhook subjects. They do not remove subjects, because another repository config may use the same subject or pattern and the stream may hold subjects that Octoba does not manage. Both commands fail when the stream rejects a subject or pattern, including when another stream already captures it. The cluster credential must allow stream updates.

The stream must use `limits` retention. The dispatcher acknowledges a message after it creates each matching workflow, or publishes a dead letter for the workflows it cannot create. `octoba work` then fetches the message by sequence. `max_age` must exceed the longest time a Workflow may wait to start. `octoba bootstrap` checks the retention setting.

Set `duplicate_window` to cover Workflow retries and webhook retries. `octoba work` and the webhook gateway set `Nats-Msg-Id`.

## Limits

`limits` values use Kubernetes quantity units.

`limits.natsPayload` is the maximum NATS message payload for input and output messages. Defaults to the server's `max_payload`. Octoba uses the smaller of this value and the server's `max_payload`.

## Secret

The operator creates the Secret and references it by name. Octoba never stores the Secret in a repository.

`octoba bootstrap` derives `auth` from the credential keys and enables `tls` when `ca.crt` is present. It rejects a Secret with keys for more than one auth method.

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

A Secret belongs to one namespace. `octoba apply` copies it into the namespace set by the repository config. The copy name uses the [normalized repository identifier](commands.md) and the config name.

## Consumers

`octoba apply` validates that the required keys exist by name. It does not write secret values into resources other than the Secret copy.

`octoba bootstrap` renders the connection into the dispatcher Deployment. `octoba webhooks` renders it into the webhook gateway Deployment. `octoba apply` renders it into the work step environment. The components do not read the cluster config at runtime.
