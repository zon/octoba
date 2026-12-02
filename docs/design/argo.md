# Argo Design

How Octoba integrates with Argo Workflows and Events.

## Input

`octoba apply` generates for each workflow in the Octoba namespace:

* An EventSource subscribed to a NATS subject
* A Sensor responding to the event that triggers an Argo Workflow
* A WorkflowTemplate defining the workflow
* A ServiceAccount for the sensor
* ClusterRole and RoleBinding allowing the sensor to create list and get workflows

A NATS JetStream EventBus is created in the Octoba namespace if none already exists. The EventSource uses the NATS connection from the [cluster config](cluster-config.md).

## Output

`octoba apply` creates workflow templates with two steps:

* A step that performs work from config
* A [relay](./commands.md#octoba-relay) step that publishes it's input to NATS

The work step includes output parameters that match the Octoba workflow config. An empty dir is mounted at `/outputs`. The relay step takes the work output as input. The Argo integration enforces required parameters and defaults. `octoba relay` only publishes what it is given.
