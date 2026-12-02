# Argo Design

How Octoba integrates with Argo Workflows and Events.

## Input

Argo Events resources are shared within a config. `octoba apply` creates one EventSource and one Sensor per `.octoba/*.yaml` config in the Octoba namespace. Their names include the [normalized repository identifier](commands.md) and the config name.

* The EventSource has one event for each unique subject in the config.
* The Sensor has one dependency for each unique subject and one trigger for each workflow. A trigger's `conditions` is the OR of its workflow's normalized subject names.

EventSource event names and Sensor dependency names are normalized from the subject. A name is `e-<normalized>-<hash>`. `<normalized>` is the lowercased subject with every non-alphanumeric character replaced by `-` and leading or trailing `-` trimmed. `<hash>` is 8 characters of a hash of the full subject. The normalized part is truncated so the full name fits 63 characters. The prefix keeps the name a valid Sensor condition identifier. The hash keeps names unique when subjects normalize to the same value. `octoba apply` errors if two different subjects produce the same name. `{{subject}}` still returns the raw subject.

`octoba bootstrap` creates the sensor ServiceAccount in the Octoba namespace and the ClusterRole. They are shared by every Sensor. A RoleBinding in each workflow namespace binds the ServiceAccount and lets the sensor create and read workflows there. Its name uses the [normalized repository identifier](commands.md) and the config name.

`octoba bootstrap` creates and owns the `default` NATS JetStream EventBus in the Octoba namespace. EventSources use it through `eventBusName`. EventSources subscribe to the NATS server from the [cluster config](cluster-config.md). Webhook events arrive with the provider payload as the body and the webhook headers as NATS headers.

The WorkflowTemplate is created per workflow in the namespace from the repository config. Its name is the workflow name, which defaults to the normalized `<file-name>-<subject>`. The Sensor sets that namespace on each Workflow it submits and references the WorkflowTemplate there. The Workflow gets a generated name from the same workflow name.

## Output

`octoba apply` creates workflow templates with two steps:

* A work step that runs the configured command
* A [relay](./commands.md#octoba-relay) step that publishes its input to NATS

The work step writes each output to its file path under `/outputs`. `/outputs` is an emptyDir in the work step pod. The template declares an Argo output parameter for each output, reading the file with `valueFrom.path`. A `default` becomes the parameter's `valueFrom.default`. The relay step receives those values as input parameters. The Argo controller carries the content between the step pods, so the steps do not share a volume.

The work step can call [`octoba validate`](./commands.md) before writing output to check it fits. The relay step publishes the content it receives. The Argo integration enforces required parameters and defaults. `octoba relay` only publishes what it is given.
