# Commands Design

## `octoba --version`

Prints the version of the running build.

## Global Options

* `--context` — Target this Kubernetes context. It goes before or after the command name. It overrides `context` in [`.octoba/config.yaml`](config.md).

## `octoba apply`

Reads [`.octoba/config.yaml`](config.md). It validates the file and converts it to an [`OctobaConfig`](octoba-config.md). It writes the resource and waits for `Ready=True`.

Steps:

* Load the config file, its schema files, and the cluster config
* Connect with the Kubernetes context from `--context` or the config
* Resolve the [repository identity](#repository-identity) from `--repo` or the Git origin
* Validate the config and [convert it](config.md#conversion) to the rigid CR form
* Reject a `namespace` that is not in `repoNamespaces`
* Write the `octoba-git` Secret from the Git options for each missing key
* Write the OpenCode Secret when any trigger or schedule has an effective model
* Server-side apply the `OctobaConfig` in the config's `namespace`
* Wait for `status.conditions[Ready]` to become true for the generation you applied
* Fail early when the condition reports a final problem

The command fails when the config is invalid, the API rejects the CR, the status reports a final problem, or the timeout passes. See [OctobaConfig Status](octoba-config.md#status).

On failure, it prints the latest `Ready` condition reason and message. A timeout prints the condition the controller last wrote.

It does not connect to NATS. It does not render WorkflowTemplates, work ConfigMaps, CronWorkflows, consumers, or stream subjects. The [controller](controller.md) does that.

It does not create RoleBindings or the `octoba-nats` Secret copy. The chart creates them for every namespace in `repoNamespaces`.

It manages one `OctobaConfig` per repository. It does not delete generated resources. The controller removes resources that the spec no longer produces, including CronWorkflows. See [OctobaConfig](octoba-config.md#lifecycle).

Options:

* `--repo` — Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--git-private-key` — Path to the SSH private key for a missing `octoba-git` Secret
* `--git-known-hosts` — Path to the known hosts file for a missing `octoba-git` Secret
* `--github-app-id` — GitHub App ID for a missing `octoba-git` Secret
* `--github-app-private-key` — Path to the GitHub App PEM private key for a missing `octoba-git` Secret
* `--model-api-key <provider>=<path>` — API key for an OpenCode provider. Repeat for each provider
* `--timeout` — How long to wait for the `Ready` condition. Defaults to `2m`

It needs each Git option for a missing key. The known hosts option is optional.

### Repository Identity

`<repo>` is the repository identifier: `<normalized-path>-<hash>`, for example `zon-octoba-1a2b3c4d`.

`<normalized-path>` is the lowercased repository path, for example `zon/octoba`. Octoba replaces every non-alphanumeric character with `-` and trims leading or trailing `-`. `<hash>` uses 8 characters of a hash of the full host and path.

Octoba truncates `<normalized-path>` so the full label value fits 63 characters. It stores the full host and path in the `octoba.io/repo` annotation. The value comes from `--repo`, or from the Git origin when the flag is absent.

The identifier names the `OctobaConfig`, sets its `part-of` label, and prefixes the default workflow names.

## `octoba delete`

Deletes the `OctobaConfig` for a repository and waits for its finalizer. It connects with the Kubernetes context from `--context` or the config.

It deletes:

* The `OctobaConfig`
* The OpenCode Secret for the repository, when it still exists
* Its CronWorkflows, through Kubernetes garbage collection
* The Workflows those CronWorkflows started, through Argo garbage collection

The finalizer stops dispatch and deletes the consumer. Kubernetes garbage collection removes the generated resources.

It does not delete:

* Stream subjects
* The `octoba-git` Secret, the `octoba-nats` Secret copies, or the Secrets a config mounts
* The controller Deployment, ServiceAccount, ClusterRole, or the chart RoleBindings
* The webhook gateway
* The cluster ConfigMap
* Workflows that triggers already created

Options:

* `--repo` — Repository host and path. Defaults to the Git origin
* `--timeout` — How long to wait for the finalizer. Defaults to `2m`

## `octoba bootstrap`

Checks the NATS Secret and stream against the [cluster config](cluster-config.md) requirements. It changes no Kubernetes resource. Run it before installing or upgrading the [Helm chart](helm.md).

It fails when:

* The Secret has keys for more than one auth method.
* The server is older than 2.15.4.
* The stream does not exist or does not use `limits` retention.
* The stream limits do not cover `dispatchTimeout`.

Options:

* `--namespace | -n` — Namespace holding the NATS Secret. Defaults to `octoba`
* `--nats-url` — NATS URL
* `--nats-secret` — Existing Secret holding NATS credentials and TLS files. Defaults to `nats`
* `--nats-stream` — Name of the JetStream stream carrying application messages. Defaults to `octoba`
* `--dispatch-timeout` — Deadline for dispatch. Defaults to `1h`

## `octoba controller`

Runs the combined controller and dispatch service. It watches `OctobaConfig` resources and the `cluster` ConfigMap. It renders resources including CronWorkflows, writes the webhook routes, manages consumers, and dispatches messages. See [Controller](controller.md) and [Schedule](schedule.md).

The [Helm chart](helm.md) deploys it. Users do not normally run it by hand.

## `octoba gateway`

Runs the webhook gateway. The [Helm chart](helm.md#webhooks) deploys it. See [Webhooks](webhooks.md#command) for its config, routes, secret, and environment inputs.

Users do not normally run it by hand.

## `octoba work`

Runs one work step. The [controller](controller.md) generates the WorkflowTemplate and work ConfigMap that run it. It gives the workflow command an installation token for authenticated `gh` commands. A trigger step fetches its source message. A schedule step runs without a source message. See [Work](work.md), [Git Auth](git-auth.md#commands), [Dead Letter](dead-letter.md), and [Schedule](schedule.md#work).

Users do not normally run it by hand.

## `octoba validate <subject> [<file>]`

Checks one [output](config.md#output) before a workflow writes it. It reads `<file>`, or standard input when `<file>` is absent or `-`. It does not write the output file or connect to NATS.

It reads the work ConfigMap at `/etc/octoba/work.yaml`. It requires `<subject>` to name one of the current workflow's outputs. Any other subject is an error.

The subject must be a literal NATS subject. The content must be UTF-8 JSON and fit `limits.natsPayload`. When the output sets `fanout`, the content must be a JSON array and each item must fit the limit. When the output names a [schema](schema.md#output), the content must match it.

It exits 0 when every check passes. It exits 1 on a check failure, a missing file, or an unexpected subject.

The work step provides the environment, including the payload limit from the cluster config.

## `octoba output <subject> [<file>]`

Uses the same interface and checks as [`octoba validate`](#octoba-validate-subject-file), then writes one [output](config.md#output) file. Like `octoba validate`, it does not connect to NATS.

It exits 0 when it writes the file. It exits 1 when it cannot write the file or a check fails.

[`octoba work`](work.md#output) publishes the file when the command finishes, like any other output.

The workflow command calls it directly, for example `octoba output orders.done result.json` or `jq -n '{id: 1}' | octoba output orders.done`.

## `octoba publish <subject> [<file>]`

Posts an Argo Workflow in the target namespace that publishes one message to `<subject>` through the workflow output path. It reads `<file>`, or standard input when `<file>` is `-`. It uses an empty payload when `<file>` is absent. It does not connect to NATS.

It reads the `OctobaConfig` resources in the target namespace. The namespace comes from `--namespace`, or from `namespace` in [`.octoba/config.yaml`](config.md) when you omit the flag. It matches `<subject>` against trigger subject patterns. The subject must be a literal NATS subject.

It fails before creating the Workflow when a matching trigger sets `input.schema`. It also fails when a matching trigger requires an input and the payload is empty. Octoba allows an empty payload when no matching trigger requires an input.

It reads the `cluster` ConfigMap for the NATS connection, payload limit, and workflow TTL. The Workflow carries the payload in its environment, so anyone who can read the Workflow can read the payload. Do not use publish payloads for sensitive data. The Workflow uses the matching config's [`publishImage`](config.md#publish-image). Without it, the Workflow uses the plain `ghcr.io/zon/octoba` image matching the CLI version.

It exits 0 when it creates the Workflow. It exits 1 when a check fails, no trigger matches, it cannot read a file, or the API rejects the Workflow.

## `octoba input`

Prints the workflow input to standard output. It reads the message body from `/inputs/body.json`, which [`octoba work`](work.md#input) writes before the command runs.

When the file is absent, such as in a [schedule](schedule.md) step, it prints nothing and exits 0. It exits 1 when it cannot read the input or write standard output. It does not read the work ConfigMap or connect to NATS.

The workflow command calls it directly, for example `octoba input | jq .id`.
