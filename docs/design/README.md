# Design

## Objectives

* [Workflows](objectives/workflows.md) — run container workflows from repository config on Kubernetes
* [Event Flows](objectives/events.md) — connect workflows through NATS messages
* [Schedules](objectives/schedules.md) — run workflows on cron schedules
* [Webhooks](objectives/webhooks.md) — start event flows from GitHub webhooks
* [Reliability](objectives/reliability.md) — retry failures and report them through dead letters
* [Cluster](objectives/cluster.md) — serve every repository from one cluster installation
* [Release](objectives/release.md) — ship and upgrade versioned app and chart releases

## Experience

* [Config](experience/config.md) — the `.octoba/config.yaml` repository config schema
* [Schema](experience/schema.md) — how Octoba validates workflow input and output with JSON Schema
* [OctobaConfig](experience/octoba-config.md) — the `OctobaConfig` custom resource and its status
* [Controller](experience/controller.md) — the combined controller and dispatch service
* [Git Auth](experience/git-auth.md) — how `octoba work` authenticates repository clones and `gh` commands
* [NATS Connection](experience/nats-connection.md) — how Octoba components start, lose, and recover their NATS connections
* [Dead Letter](experience/dead-letter.md) — how Octoba handles a workflow failure
* [Cluster Config](experience/cluster-config.md) — cluster-wide settings, including NATS
* [Helm](experience/helm.md) — the chart that installs the shared resources and repo namespace access
* [Commands](experience/commands.md) — the `octoba` CLI commands
* [Webhooks Config](experience/webhooks-config.md) — the webhook gateway config schema
* [Webhooks](experience/webhooks.md) — how the webhook gateway handles requests and publishes events
* [Argo Workflows](experience/argo.md) — how the controller renders and runs workflows
* [Schedule](experience/schedule.md) — how the controller creates and manages CronWorkflows
* [Consumers](experience/consumers.md) — how the controller consumes the application stream
* [Work](experience/work.md) — how a work step runs and publishes output
* [OpenCode](experience/opencode.md) — how Octoba renders and mounts the OpenCode config
* [OCR](experience/ocr.md) — how Octoba sets up OCR credentials for a work step
* [Release](experience/release.md) — how Octoba builds, installs, and upgrades a release
