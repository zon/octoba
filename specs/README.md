# Specs

- [Config](config.md) — parse and validate `.octoba/config.yaml`, resolve its defaults, and derive repository, workflow, prompt, OpenCode model, subject, input, and output settings.
- [OctobaConfig](octoba-config.md) — define the custom resource, its status, and the controller behavior that renders resources, updates the stream, and manages consumers.
- [Repository Apply](repository-apply.md) — apply and delete a repository's `OctobaConfig`, including Git and OpenCode credentials.
- [Cluster Config](cluster-config.md) — cluster-wide settings and the Helm chart that installs the CRD, controller, and shared resources.
- [Webhooks Config](webhooks-config.md) — validate the webhook gateway config and derive its stream subjects.
- [Webhooks](webhooks.md) — deploy the webhook gateway and publish signed GitHub events to the stream.
- [Message Dispatch](message-dispatch.md) — consume the stream and create Argo Workflows from `OctobaConfig` resources.
- [Work](work.md) — run a workflow step from a dispatched message, publish its outputs, and dead-letter failures.
- [NATS Connection](nats-connection.md) — start, lose, and recover the NATS connection, and gateway readiness.
- [Validate](validate.md) — check an output subject and payload before publishing.
- [Release](release.md) — build, publish, install, and upgrade an Octoba release and chart.
