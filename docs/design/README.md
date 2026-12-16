# Design

- [Config](config.md) — the `.octoba/config.yaml` repository config schema
- [Schema](schema.md) — how Octoba validates workflow input and output with JSON Schema
- [OctobaConfig](octoba-config.md) — the `OctobaConfig` custom resource and its status
- [Controller](controller.md) — the combined controller and dispatch service
- [Git Auth](git-auth.md) — how `octoba work` authenticates repository clones and `gh` commands
- [NATS Connection](nats-connection.md) — how Octoba components start, lose, and recover their NATS connections
- [Dead Letter](dead-letter.md) — how Octoba handles a workflow failure
- [Cluster Config](cluster-config.md) — cluster-wide settings, including NATS
- [Helm](helm.md) — the chart that installs the shared resources and repo namespace access
- [Commands](commands.md) — the `octoba` CLI commands
- [Webhooks Config](webhooks-config.md) — the webhook gateway config schema
- [Webhooks](webhooks.md) — how the webhook gateway handles requests and publishes events
- [Argo Workflows](argo.md) — how the controller renders and runs workflows
- [Schedule](schedule.md) — how the controller creates and manages CronWorkflows
- [Consumers](consumers.md) — how the controller consumes the application stream
- [Work](work.md) — how a work step runs and publishes output
- [OpenCode](opencode.md) — how Octoba renders and mounts the OpenCode config
- [Release](release.md) — how Octoba builds, installs, and upgrades a release
