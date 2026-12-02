# Command Design

## `octoba apply`

Reads every `.octoba/*.yaml` config file. It errors if they set different `octobaNamespace` values. It then reads the [cluster config](cluster-config.md) from that namespace and loops through the config files:

* Looks for existing resources with labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Errors if a generated resource already exists by name with a different or missing `part-of` or `instance` label
* Errors if the generated dispatcher ConfigMap would exceed 1 MiB
* Applies the updated resource set
* Deletes any existing resources not in the updated set

It adds stream subjects before it applies workflow resources. It applies every workflow resource before the dispatcher ConfigMap. It deletes removed resources after it updates the dispatcher ConfigMap.

When the dispatcher ConfigMap is too large, the error names the config file and tells the user to split it into multiple `.octoba/*.yaml` files.

`<config>` is the config file name minus its extension. It must be at most 63 characters, because it is a label value. `<repo>` is `<normalized-path>-<hash>`, for example `zon-octoba-1a2b3c4d`.

`<normalized-path>` is the lowercased path of the repository, for example `zon/octoba`, with every non-alphanumeric character replaced by `-` and leading or trailing `-` trimmed. `<hash>` is 8 characters of a hash of the full host and path. Octoba truncates `<normalized-path>` so the full label value fits 63 characters. It stores the full host and path in the `octoba.io/repo` annotation. The value comes from `--repo`, or from the Git origin when the flag is absent.

`octoba apply` only manages resources with the config's `part-of` and `instance` labels. It never changes a resource's `part-of` label. On a name conflict it errors and leaves the existing resource unchanged.

Shared resources use `app.kubernetes.io/component: common` and have no `part-of` or `instance` label. They belong to `octoba bootstrap` or `octoba webhooks`.

The dispatcher state ConfigMap has `app.kubernetes.io/component: dispatcher-state` and no `part-of` label. [`octoba apply`](#octoba-apply) does not manage it. See [Consumers](consumers.md#state).

`octoba apply` adds each workflow's mapped subject pattern to its `subjects` list and removes repeats.

The dispatcher ConfigMap goes to `octobaNamespace`. WorkflowTemplates and work ConfigMaps go to the namespace from the repository config. `octoba apply` searches both namespaces for existing resources.

`octoba apply` adds missing workflow subject patterns, output subjects, and dead-letter subjects to the stream in the [cluster config](cluster-config.md). It rejects a dead-letter subject that does not meet the [Dead Letter](dead-letter.md#subject) rules. It holds the stream update lease while it updates the stream. See [Cluster Config](cluster-config.md#stream).

It records the stream creation time and each subject pattern's activation sequence in the dispatcher ConfigMap. Existing patterns keep their sequence. New and changed patterns start at the next stream sequence. When the stream creation time differs from the recorded value, it resets every pattern's sequence. See [Consumers](consumers.md#start-position).

It sets each WorkflowTemplate's `ttlStrategy.secondsAfterCompletion` from the workflow `ttl` or `limits.workflowTTL`.

* `--context` — Target this Kubernetes context
* `--repo` — Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--image-repository` — Octoba image repository for the work step
* `--image-tag` — Octoba image tag

## `octoba delete`

Removes the resources that [`octoba apply`](#octoba-apply) created for a repository:

* The dispatcher ConfigMap and the dispatcher state ConfigMap in `octobaNamespace`
* The consumer in the [cluster config](cluster-config.md) stream
* The WorkflowTemplates, work ConfigMaps, RoleBinding, and NATS Secret copy in each workflow namespace
* The `Octoba` labels and `octoba.io/repo` annotations on those resources

It does not delete:

* The dispatcher Deployment, dispatcher ServiceAccount, ClusterRole, or Octoba RoleBinding
* The webhook gateway
* The cluster ConfigMap
* The stream update lease
* The source Secrets
* Workflows already created

It does not remove stream subjects.

`octoba delete` reads `.octoba/*.yaml` to find `octobaNamespace` and the workflow namespaces. It errors if the config files set conflicting `octobaNamespace` values. It deletes resources with `app.kubernetes.io/managed-by: Octoba` and `app.kubernetes.io/part-of: <repo>`. With `--config`, it also filters on `app.kubernetes.io/instance: <config>`. Without `--config`, it deletes every config file for the repository.

It deletes the dispatcher ConfigMap first, then the state ConfigMap, the consumer, and the remaining resources. It reads the [cluster config](cluster-config.md) to delete the consumer.

The dispatcher also deletes the consumer and the state ConfigMap when it sees the ConfigMap deletion.

* `--context` — Target this Kubernetes context
* `--repo` — Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--config` — Delete only this config file. Defaults to every config file

## `octoba bootstrap`

Creates the [cluster config](cluster-config.md) ConfigMap and the shared resources:

* The cluster-wide dispatcher Deployment. See [Consumers](consumers.md#active-dispatcher) for its replica and update strategy
* The dispatcher ServiceAccount, ClusterRole, and RoleBinding in the Octoba namespace

The referenced NATS Secret and `--nats-stream` stream must exist. The stream must meet the [cluster config](cluster-config.md#stream) requirements. The NATS server must be 2.10 or later. The command errors when a requirement fails.

* `--context` — Target this Kubernetes context
* `--namespace | -n` — Target this Kubernetes namespace. Defaults to `octoba`
* `--nats-url` — NATS URL
* `--nats-secret` — Existing Secret holding NATS credentials and TLS files. Defaults to `nats`
* `--nats-stream` — Name of the JetStream stream carrying application messages. Defaults to `octoba`
* `--nats-max-payload` — NATS maximum message payload. Defaults to the server value
* `--dispatch-attempts` — Dispatch attempt limit. Defaults to `5`
* `--dispatch-timeout` — Terminal deadline for dispatch. Defaults to `1h`
* `--workflow-ttl` — Workflow retention after completion. Defaults to `168h`
* `--image-repository` — Dispatcher image repository
* `--image-tag` — Dispatcher image tag

## `octoba validate <subject> <file>`

Reads `<file>`, or standard input when `<file>` is `-`. It checks JSON syntax, subject syntax, and that the content fits `limits.natsPayload`. It reads the limit from the environment or the [cluster config](cluster-config.md). It does not connect to NATS.

Workflows can validate an output file before publishing it. [`octoba work`](#octoba-work) makes the command available in the work step.

## `octoba dispatcher`

Runs the cluster-wide dispatcher service. It uses `nats.stream` from the [cluster config](cluster-config.md). [`octoba apply`](#octoba-apply) generates the ConfigMaps. See [Consumers](consumers.md) and [Argo Workflows](argo.md#dispatcher).

## `octoba work`

Runs one workflow step. [`octoba apply`](#octoba-apply) generates the WorkflowTemplate and work ConfigMap that run it. See [Work](work.md) and [Dead Letter](dead-letter.md).

Users do not normally run it by hand.

## `octoba webhooks <config>`

Deploys the webhook gateway as an HTTPS service. It terminates TLS on port 8443 and the Service exposes port 443. It handles webhook requests and publishes each provider payload to `nats.stream`. It waits for the stream to store the message, then returns 202. It returns 401 for an invalid signature, 413 for a body that is too large, and 503 when the stream does not store it. It verifies each request with the repo's GitHub webhook secret before publishing. It writes the payload as the NATS body. It copies only `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, `X-GitHub-Hook-Installation-Target-Type`, `Content-Type`, and `User-Agent` as NATS headers. It drops all other headers. The gateway uses the shared NATS credential. See [Cluster Config](cluster-config.md#trust). It sets `Nats-Msg-Id` from `X-GitHub-Delivery`, so a manual redelivery within the stream duplicate window does not queue a second message. The dispatcher consumes the messages directly. One gateway handles the whole cluster. The config lists every repo. The command replaces an existing gateway.

The gateway filters different webhook event types to different subjects. For example, a GitHub push event from the `zon/octoba` repo goes to the `github.zon/octoba.push` NATS subject. The command adds any missing subjects to the stream in the [cluster config](cluster-config.md) before it deploys the gateway. It holds the stream update lease while it updates the stream. See [Cluster Config](cluster-config.md#stream).

The `<config>` argument is a path to a [webhooks config](./webhooks-config.md) file. The command stores the file in a ConfigMap and deploys the gateway Deployment and Service. The referenced TLS Secret must exist and contain `tls.crt` and `tls.key`. The repo Secrets must exist and contain the `secret` key.

* `--context` — Target this Kubernetes context
* `--namespace | -n` — Target this Kubernetes namespace. Defaults to `octoba`
* `--image-repository` — Webhook gateway image repository
* `--image-tag` — Webhook gateway image tag
