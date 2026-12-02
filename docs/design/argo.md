# Argo Design

How Octoba integrates with Argo Workflows and Events.

## Input

Argo Events resources are shared within a config. `octoba apply` creates one EventSource and one Sensor per `.octoba/*.yaml` config in the Octoba namespace. Their names include the [normalized repository identifier](commands.md) and the config name.

* The EventSource has one event for each subject in the config.
* The Sensor has one dependency for each subject and one trigger for each workflow. Each trigger sets `conditions` to its subject dependency.

`octoba bootstrap` creates the sensor ServiceAccount in the Octoba namespace and the ClusterRole. They are shared by every Sensor. A RoleBinding in each workflow namespace binds the ServiceAccount and lets the sensor create and read workflows there. Its name uses the [normalized repository identifier](commands.md) and the config name.

`octoba bootstrap` creates and owns the `default` NATS JetStream EventBus in the Octoba namespace. EventSources use it through `eventBusName`. EventSources subscribe to the NATS server from the [cluster config](cluster-config.md). Webhook events arrive with the provider payload as the body and the webhook headers as NATS headers.

The WorkflowTemplate is created per workflow in the namespace from the repository config. Its name includes the [normalized repository identifier](commands.md), config, and workflow names. The Sensor sets that namespace on each Workflow it submits and references the WorkflowTemplate there. The Workflow gets a generated name with the same parts.

## Output

`octoba apply` creates workflow templates with two steps:

* A step that performs work from config
* A [relay](./commands.md#octoba-relay) step that publishes it's input to NATS

The work step includes output parameters that match the Octoba workflow config. The work step can call [`octoba validate`](./commands.md) before writing output to check it fits. An empty dir is mounted at `/outputs`. The relay step takes the work output as input. The Argo integration enforces required parameters and defaults. `octoba relay` only publishes what it is given.
