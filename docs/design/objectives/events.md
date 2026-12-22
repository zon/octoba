# Event Flows Objective

## Event Flows

* Octoba connects workflows through NATS messages.
* A trigger maps a subject pattern to a workflow. See [Config](../experience/config.md).
* A message on a matching subject starts a workflow for each matching trigger. See [Consumers](../experience/consumers.md).
* A workflow publishes JSON messages to output subjects when it succeeds. See [Work](../experience/work.md).
* Another trigger can listen to those subjects, so workflows form event flows across repositories.

## Messages

* A message has a JSON body and headers.
* A trigger can validate the body with a JSON Schema. See [Schema](../experience/schema.md).
* A workflow can map message values into its command, prompt, and output default values.
* A manual publish sends a message into the same stream. See [Publish](../experience/commands.md#octoba-publish-subject-file).
