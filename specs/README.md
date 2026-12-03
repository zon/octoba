# Specs

- [Config](config.md) — parse and validate repository config, resolve defaults, and derive repository, workflow, subject, input, and output names.
- [Cluster Config](cluster-config.md) — cluster-wide settings and the bootstrap command that creates them.
- [Repository Apply](repository-apply.md) — apply and delete the resources for a repository's config files.
- [Message Dispatch](message-dispatch.md) — consume the stream and create Argo Workflows from dispatcher ConfigMaps.
- [Work](work.md) — run a workflow step from a dispatched message, publish its outputs, and dead-letter failures.
- [Validate](validate.md) — check an output subject and payload before publishing.
