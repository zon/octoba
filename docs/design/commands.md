# Command Design

## `octoba apply`

Reads the [cluster config](cluster-config.md) from the cluster. It then loops through every `.octoba/*.yaml` config file and:

* Looks for existing resources with labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Applies the updated resource set
* Deletes any existing resources not in the updated set

`<config>` is the config file name minus its extension. `<repo>` is `<normalized-path>-<hash>`, for example `zon-octoba-1a2b3c4d`.

`<normalized-path>` is the lowercased path of the Git repo origin, for example `zon/octoba`, with every non-alphanumeric character replaced by `-` and leading or trailing `-` trimmed. `<hash>` is 8 characters of a hash of the full host and path. Octoba truncates `<normalized-path>` so the full label value fits 63 characters. It stores the full host and path in the `octoba.io/repo` annotation.

`octoba apply` only manages resources with the config's `part-of` and `instance` labels. Shared resources use `app.kubernetes.io/component: common` and have no `part-of` or `instance` label. They belong to `octoba bootstrap` or `octoba webhooks`.

Argo Events resources go to `octobaNamespace`. Workflow templates go to the namespace from the config. Each config gets one EventSource and one Sensor. Both namespaces are searched for existing resources.

* `--context` - Target this Kubernetes context

## `octoba bootstrap`

Creates the [cluster config](cluster-config.md) ConfigMap and the shared resources:

* The `default` NATS JetStream EventBus
* The sensor ServiceAccount and ClusterRole

The referenced NATS Secret must already exist.

* `--context` - Target this Kubernetes context
* `--namespace | -n` - Target this Kubernetes namespace. Defaults to `octoba`
* `--nats-url` - NATS URL
* `--nats-secret` - Existing Secret holding NATS credentials and TLS files. Defaults to `nats`

## `octoba relay <subject>=<message>...`

Takes one or more `<subject>=<message>` pairs as arguments. `<subject>` is the NATS subject that will publish `<message>`. `<message>` should be a UTF-8 JSON value or empty. `<subject>=` is a valid argument. Valid non-empty JSON values are published. Empty JSON values are ignored. If one message is invalid JSON `octoba relay` errors and publishes nothing.

## `octoba webhooks <config>`

Deploys the webhook gateway. It handles webhook requests and relays them as [CloudEvents](https://github.com/cloudevents/spec) to NATS subjects. One gateway can handle webhooks for a whole cluster.

Different event sources and types are filtered to different subjects. A GitHub push event from the `zon/octoba` repo sends a message to the `github.zon/octoba.push` NATS subject for example.

The `<config>` argument is a path to a [webhooks config](./webhooks-config.md) file. The command stores the file in a ConfigMap and deploys the gateway Deployment and Service.

* `--context` - Target this Kubernetes context
* `--namespace | -n` - Target this Kubernetes namespace. Defaults to `octoba`
* `--image-repository` - Webhook gateway image repository
* `--image-tag` - Webhook gateway image tag
