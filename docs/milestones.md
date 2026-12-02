# Milestones

## CLI Foundation

Octoba builds as a Go CLI with the shared rules every command uses: config parsing and validation, repository and workflow naming, subject patterns, input mapping, and output naming.

Done when `octoba` builds, the unit suite covers every rule in [Config](design/config.md), and CI runs the fast test layers.

## Cluster Bootstrap

`octoba bootstrap` creates the cluster config, the dispatcher Deployment, and its RBAC. It validates the NATS Secret, stream settings, and server version.

Done when bootstrap succeeds on a kind cluster and rejects each invalid Secret, stream, and limit case.

## Repository Apply

`octoba apply` and `octoba delete` manage a repository's resources. They render WorkflowTemplates, work ConfigMaps, dispatcher ConfigMaps, RoleBindings, and Secret copies. They update stream subjects under the lease and record activation sequences.

Done when a fixture applies, updates, and deletes cleanly, and the integration path test passes.

## Message Dispatch

The dispatcher turns stream messages into Argo Workflows. It owns consumer and state lifecycle, start positions, idempotent Workflow names, dispatch retries and deadlines, and dead letters.

Done when seam tests cover every startup and replace case in [Consumers](design/consumers.md) and an integration test dispatches a message to a Workflow.

## Work Steps

`octoba work` runs a workflow step and publishes its output. `octoba validate` checks an output before publish. This milestone covers input fetch, mapping, command execution, output defaults, dedupe, and dead letters.

Done when seam tests cover each exit code and the end-to-end suite runs a workflow from message to output.

## Webhooks

`octoba webhooks` deploys the gateway. The gateway verifies GitHub signatures, filters events, and publishes webhook messages.

Done when a signed webhook in the end-to-end suite creates a message that a workflow consumes.

## Release

The project ships a container image and an installable release. The kind suite proves bootstrap, apply, dispatch, work, webhooks, delete, and replay together. Docs cover install and upgrade.

Done when `just test-e2e` passes on main, images publish, and the first version is tagged.
