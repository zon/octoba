# Command Design

## `octoba apply`

Reads the [cluster config](cluster-config.md) from the cluster. It then loops through every `.octoba/*.yaml` config file and:

* Looks for existing resources labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Deletes any existing resources not in the updated set
* Applies the updated resource set

`<config>` is the config file name minus it's extension. `<repo>` is the base name of the Git repo origin.

Common resources are generated before the loop using a similar process. They use use `app.kubernetes.io/component: common` instead of `app.kubernetes.io/instance`.

* `--context` - Target this Kubernetes context

## `octoba bootstrap`

Creates the [cluster config](cluster-config.md) ConfigMap from the NATS connection settings. The referenced Secret must already exist.

* `--context` - Target this Kubernetes context
* `--namespace | -n` - Target this Kubernetes namespace. Defaults to `octoba`
* `--nats-url` - NATS URL
* `--nats-secret` - Existing Secret holding NATS credentials and TLS files. Defaults to `nats`

## `octoba relay <subject>=<message>...`

Takes one or more `<subject>=<message>` pairs as arguments. `<subject>` is the NATS subject that will publish `<message>`. `<message>` should be a UTF-8 JSON value or empty. `<subject>=` is a valid argument. Valid non-empty JSON values are published. Empty JSON values are ignored. If one message is invalid JSON `octoba relay` errors and publishes nothing.

## `octoba webhooks <config>`

Start Octoba as a webhook gateway. This service handles webhook requests and relays them as [CloudEvents](https://github.com/cloudevents/spec) to NATS subjects. One gateway can handle webhooks for a whole cluster.

Different event sources and types are filtered to different subjects. A GitHub push event from the `zon/octoba` repo sends a message to the `github.zon/octoba.push` NATS subject for example.

The `<config>` argument is a path to a [webhooks config](./webhooks-config.md) file.