# Command Design

## `octoba apply`

Loops through every `.octoba/*.yaml` config file and:

* Looks for existing resources labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Deletes any existing resources not in the updated set
* Applies the updated resource set

`<config>` is the config file name minus it's extension. `<repo>` is the base name of the Git repo origin.

Common resources are generated before the loop using a similar process. They use use `app.kubernetes.io/component: common` instead of `app.kubernetes.io/instance`.

## `octoba relay`

Takes workflow input, validates it, and publishes to NATS subjects.

## `octoba webhooks <config>`

Start Octoba as a webhook gateway. This service handles webhook requests and relays them as [CloudEvents](https://github.com/cloudevents/spec) to NATS subjects. One gateway can handle webhooks for a whole cluster.

Different event sources and types are filtered to different subjects. A GitHub push event from the `zon/octoba` repo sends a message to the `github.zon/octoba.push` NATS subject for example.

The `<config>` argument is a path to a [webhooks config](./webhooks-config.md) file.