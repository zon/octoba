# Specs

- [Config](config.md) — parse and validate repository config, resolve its defaults, and derive repository, workflow, prompt, OpenCode model, subject, input, and output settings.
- [Cluster Config](cluster-config.md) — cluster-wide settings and the Helm chart that installs them.
- [Repository Apply](repository-apply.md) — apply and delete the repository-specific Kubernetes and NATS resources, including OpenCode provider credentials.
- [Webhooks Config](webhooks-config.md) — validate the webhook gateway config and derive its stream subjects.
- [Webhooks](webhooks.md) — deploy the webhook gateway and publish signed GitHub events to the stream.
- [Message Dispatch](message-dispatch.md) — consume the stream and create Argo Workflows from dispatcher ConfigMaps.
- [Work](work.md) — run a workflow step from a dispatched message, publish its outputs, and dead-letter failures.
- [Validate](validate.md) — check an output subject and payload before publishing.
- [Release](release.md) — build, publish, install, and upgrade an Octoba release and chart.
