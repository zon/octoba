# Command Design

## `octoba apply`

Reads every `.octoba/*.yaml` config file. It errors if they set different `octobaNamespace` values. It then reads the [cluster config](cluster-config.md) from that namespace and loops through the config files:

* Looks for existing resources with labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Errors if a generated resource already exists by name with a different or missing `part-of` label
* Applies the updated resource set
* Deletes any existing resources not in the updated set

`<config>` is the config file name minus its extension. `<repo>` is `<normalized-path>-<hash>`, for example `zon-octoba-1a2b3c4d`.

`<normalized-path>` is the lowercased path of the repository, for example `zon/octoba`, with every non-alphanumeric character replaced by `-` and leading or trailing `-` trimmed. `<hash>` is 8 characters of a hash of the full host and path. Octoba truncates `<normalized-path>` so the full label value fits 63 characters. It stores the full host and path in the `octoba.io/repo` annotation. The value comes from `--repo`, or from the Git origin when the flag is absent.

`octobaNamespace` defaults to `octoba`. All config files must resolve to the same value. `octoba apply` errors if the effective values differ.

`octoba apply` only manages resources with the config's `part-of` and `instance` labels. It never changes a resource's `part-of` label. If a generated resource already exists by name with a different or missing `part-of`, it errors and leaves the resource unchanged.

Shared resources use `app.kubernetes.io/component: common` and have no `part-of` or `instance` label. They belong to `octoba bootstrap` or `octoba webhooks`.

`octoba apply` adds each workflow's mapped subject to its `subjects` list and removes repeats.

The dispatcher ConfigMap goes to `octobaNamespace`. Workflow templates go to the namespace from the config. Each config gets one dispatcher ConfigMap. Both namespaces are searched for existing resources.

* `--context` - Target this Kubernetes context
* `--repo` - Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--image-repository` - Octoba image repository for the relay step
* `--image-tag` - Octoba image tag

## `octoba delete`

Removes the resources that [`octoba apply`](#octoba-apply) created for a repository:

* The dispatcher ConfigMap in `octobaNamespace`
* The WorkflowTemplates, RoleBinding, and NATS Secret copy in each workflow namespace
* The `Octoba` labels and `octoba.io/repo` annotations on those resources

It does not delete the dispatcher Deployment, the dispatcher ServiceAccount, ClusterRole, or Octoba RoleBinding, the webhook gateway, the cluster ConfigMap, or the source Secrets. It does not delete Workflows already created.

`octoba delete` reads `.octoba/*.yaml` to find `octobaNamespace` and the workflow namespaces. It errors if the config files set conflicting `octobaNamespace` values. It deletes resources with `app.kubernetes.io/managed-by: Octoba` and `app.kubernetes.io/part-of: <repo>`. With `--config`, it also filters on `app.kubernetes.io/instance: <config>`. Without `--config`, it deletes every config for the repository. It deletes the dispatcher ConfigMap first, then the remaining resources.

* `--context` - Target this Kubernetes context
* `--repo` - Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--config` - Delete only this config. Defaults to every config

## `octoba bootstrap`

Creates the [cluster config](cluster-config.md) ConfigMap and the shared resources:

* The cluster-wide dispatcher Deployment
* The dispatcher ServiceAccount, ClusterRole, and RoleBinding in the Octoba namespace

The referenced NATS Secret must already exist.

* `--context` - Target this Kubernetes context
* `--namespace | -n` - Target this Kubernetes namespace. Defaults to `octoba`
* `--nats-url` - NATS URL
* `--nats-secret` - Existing Secret holding NATS credentials and TLS files. Defaults to `nats`
* `--nats-stream` - Name of the JetStream stream carrying application messages. Defaults to `octoba`
* `--nats-max-payload` - NATS maximum message payload. Defaults to the server value
* `--argo-output-limit` - Argo output parameter limit. Defaults to 256Ki
* `--image-repository` - Dispatcher image repository
* `--image-tag` - Dispatcher image tag

## `octoba relay <subject>=<message>...`

Takes one or more `<subject>=<message>` pairs as arguments. `<subject>` is the NATS subject that will publish `<message>`. `<message>` should be a UTF-8 JSON value or empty. `<subject>=` is a valid argument. Valid non-empty JSON values are published. Empty JSON values are ignored.

`octoba relay` validates every message before publishing. It checks JSON syntax, that the subject can be published to, and that the message fits `limits.natsPayload` from the [cluster config](cluster-config.md). It does not validate a schema. It publishes to `nats.stream` and waits for the stream acknowledgement. A missing acknowledgement is an error.

## `octoba validate <subject>=<message>...`

Takes the same arguments as `octoba relay` and does not publish. It checks only that each message can be sent, using the same JSON and subject checks. It also checks that the message fits the smaller of `limits.argoOutput` and `limits.natsPayload` from the [cluster config](cluster-config.md). It does not validate a schema. It uses the same NATS connection settings as `octoba relay`.

Workflows can call it before writing output to predict whether the output fits.

## `octoba dispatcher`

Runs the cluster-wide dispatcher service. It watches dispatcher ConfigMaps in the Octoba namespace. It consumes each subject from the application NATS stream with a durable consumer. For each matching workflow, it resolves the input mapping and creates a Workflow from the WorkflowTemplate. It acknowledges the source message only after the Workflow create succeeds. It uses a deterministic Workflow name from the source message ID, so a redelivery does not create a second Workflow.

It uses `nats.stream` from the [cluster config](cluster-config.md). The ConfigMaps are generated by [`octoba apply`](#octoba-apply).

## `octoba webhooks <config>`

Deploys the webhook gateway as an HTTPS service. It terminates TLS on port 8443, and the Service exposes port 443. It handles webhook requests and publishes the provider payload to `nats.stream`, waiting for the acknowledgement. If the stream does not acknowledge, it returns a 500 so GitHub retries. It verifies each request with the repo's GitHub webhook secret before relaying. It writes the payload as the NATS body and the webhook headers as NATS headers. The dispatcher consumes them directly. One gateway can handle webhooks for a whole cluster.

Different webhook event types are filtered to different subjects. A GitHub push event from the `zon/octoba` repo sends a message to the `github.zon/octoba.push` NATS subject for example.

The `<config>` argument is a path to a [webhooks config](./webhooks-config.md) file. The command stores the file in a ConfigMap and deploys the gateway Deployment and Service. The referenced TLS Secret must exist and contain `tls.crt` and `tls.key`. The repo Secrets must exist and contain the `secret` key.

* `--context` - Target this Kubernetes context
* `--namespace | -n` - Target this Kubernetes namespace. Defaults to `octoba`
* `--image-repository` - Webhook gateway image repository
* `--image-tag` - Webhook gateway image tag
