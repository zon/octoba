# Specs

- [Config](config.md) — parse and validate `.octoba/config.yaml`, resolve its defaults, and derive repository, webhook, trigger, schedule, workflow, prompt, OpenCode model, subject, input, output, and schema settings.
- [Schema](schema.md) — validate workflow input and output bodies against named JSON Schema documents.
- [OctobaConfig](octoba-config.md) — define the custom resource, its status, and the controller behavior that renders WorkflowTemplates, work ConfigMaps, CronWorkflows, and the stream consumer.
- [Schedule](schedule.md) — run a workflow on a cron schedule through a controller-owned CronWorkflow, including schedule work and dead letters.
- [Repository Apply](repository-apply.md) — apply and delete a repository's `OctobaConfig`, including Git and OpenCode credentials.
- [Cluster Config](cluster-config.md) — cluster-wide settings and the Helm chart that installs the CRD, controller, and shared resources.
- [Webhooks Config](webhooks-config.md) — validate the webhook gateway TLS and repo config and match repo URIs to their Secrets.
- [Webhooks](webhooks.md) — deploy the webhook gateway and publish signed GitHub events to the stream.
- [Message Dispatch](message-dispatch.md) — consume the stream and create Argo Workflows from trigger messages.
- [Work](work.md) — run a trigger or schedule workflow step, set up OCR credentials, validate its bodies, publish its outputs, and dead-letter failures.
- [NATS Connection](nats-connection.md) — start, lose, and recover the NATS connection, and gateway readiness.
- [Validate](validate.md) — check an output subject and payload before publishing.
- [Output](output.md) — check an output and write its output file before publishing.
- [Input](input.md) — print the workflow input to standard output.
- [Publish](publish.md) — post a Workflow that publishes a message to a trigger subject.
- [Release](release.md) — build, publish, install, and upgrade an Octoba release and chart.
