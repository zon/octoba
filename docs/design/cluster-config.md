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
limits:
  natsPayload: 1M
  argoOutput: 256Ki
```

`url` holds one or more comma-separated NATS URLs.

`secret` names the Secret holding credentials and TLS files.

`auth` selects the authentication method. Omit it when the server does not require authentication.

`tls` enables TLS. The client verifies the server certificate with `ca.crt`.

`limits` values use Kubernetes quantity units.

`limits.natsPayload` is the maximum NATS message payload. Defaults to the server's `max_payload`. Octoba uses the smaller of this value and the server's `max_payload`.

`limits.argoOutput` is the per-message limit Octoba enforces for Argo output parameters. Defaults to `256Ki`. Argo fixes its script `result` limit at `256Ki`. The workflow size limit is configurable with `MAX_WORKFLOW_SIZE` and defaults to `1Mi`. Set `argoOutput` below that limit.

The Argo EventBus has its own `maxPayload` setting for EventSource to Sensor messages. It does not affect the application NATS.

`octoba bootstrap` writes `auth` and `tls` from the keys in the Secret.

## Secret

The Secret is created by the operator and referenced by name. It is never stored in a repository.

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

`octoba apply` validates the required keys exist by name. It copies the Secret into the workflow namespace. It does not write secret values into generated resources.

`octoba webhooks` renders the connection into the webhook gateway Deployment. `octoba apply` renders it into:

* The [EventSource](argo.md) `url`, `auth`, and `tls` fields
* The relay step environment

None of these read the cluster config at runtime.

This config does not set the Argo EventBus. The EventSource gets that from `eventBusName`. See [Argo](argo.md).
