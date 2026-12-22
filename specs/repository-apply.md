# Repository Apply Specification

## Purpose

Apply and delete a repository's `OctobaConfig` and the Secrets it needs. The controller owns rendering, stream changes, webhook routes, and consumers. See [Commands Design](../docs/design/experience/commands.md#octoba-apply), [OctobaConfig Design](../docs/design/experience/octoba-config.md), and [Git Auth Design](../docs/design/experience/git-auth.md).

## Requirements

### Requirement: Apply Command

`octoba apply` SHALL read [`.octoba/config.yaml`](config.md) and the [cluster config](cluster-config.md).

It SHALL use the [config context](config.md#requirement-kubernetes-context) unless `--context` is set.

It SHALL resolve the [repository identifier](config.md#requirement-repository-identity) from `--repo` when set, otherwise from the Git origin.

It SHALL validate the config, convert it to [`OctobaConfig.spec`](octoba-config.md#requirement-spec-conversion), write the required Secrets, and server-side apply the resource in the config namespace.

It SHALL wait for `status.conditions[Ready]` to become true for the applied generation.

It SHALL fail when:

* The config is invalid
* A schema file is missing, outside the repository, unreadable, or invalid
* A trigger input or output names a missing schema
* The cluster config is missing
* The `namespace` is not in `repoNamespaces`
* A required Secret or key is missing
* The API rejects the resource
* The status reports a final problem
* The timeout passes

It SHALL print the latest `Ready` condition reason and message on failure.

It MUST NOT connect to NATS. It MUST NOT render WorkflowTemplates, work ConfigMaps, CronWorkflows, webhook routes, consumers, or stream subjects.

It SHALL manage one `OctobaConfig` per repository. It MUST NOT delete generated resources. The controller removes resources the spec no longer produces.

#### Scenario: Config is applied

- GIVEN a valid `.octoba/config.yaml` and an installed chart
- WHEN the user runs `octoba apply`
- THEN an `OctobaConfig` exists in the config namespace
- AND it carries the repository identity labels and annotation
- AND the command exits 0 after `Ready=True`

#### Scenario: NATS URL is not accepted

- GIVEN a cluster config URL that is only reachable inside the cluster
- WHEN the user runs `octoba apply --nats-url nats://127.0.0.1:14222`
- THEN the command rejects the flag

#### Scenario: Missing cluster config

- GIVEN no cluster config in the Octoba namespace
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the namespace
- AND it creates or changes no resource

#### Scenario: Invalid config changes nothing

- GIVEN a config with an invalid field
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the field
- AND it creates or changes no resource

#### Scenario: Namespace is not allowed

- GIVEN a config namespace outside `repoNamespaces`
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the namespace
- AND it creates or changes no resource

#### Scenario: Apply waits for the controller

- GIVEN an installed controller
- WHEN the user runs `octoba apply`
- THEN the command waits for the applied generation to report `Ready=True`

#### Scenario: Final status stops the wait

- GIVEN a config that mounts a missing Secret
- WHEN the user runs `octoba apply`
- THEN the command fails before the timeout
- AND it prints the `MissingSecret` reason

#### Scenario: Timeout names the last condition

- GIVEN a controller that does not reconcile before the timeout
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero
- AND it prints the last `Ready` condition

#### Scenario: CRD is missing

- GIVEN a cluster without the `OctobaConfig` CRD
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the missing resource

### Requirement: Resource Ownership

`octoba apply` SHALL create the `OctobaConfig` and the OpenCode Secret.

The `OctobaConfig` SHALL carry `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/part-of: <identifier>`, and the `octoba.io/repo` annotation.

The [controller](octoba-config.md#requirement-resource-set) SHALL own the generated WorkflowTemplates, work ConfigMaps, CronWorkflows, and the OpenCode Secret. It SHALL also maintain the `webhook-routes` ConfigMap in the Octoba namespace.

Shared resources SHALL carry `app.kubernetes.io/managed-by: Helm` and no `part-of` or `instance` label. The chart owns them.

#### Scenario: Apply owns the config

- GIVEN a valid apply
- WHEN the `OctobaConfig` is read
- THEN it carries the managed-by, part-of, and repository annotation

#### Scenario: Controller owns generated resources

- GIVEN a reconciled config
- WHEN a WorkflowTemplate is read
- THEN it carries an ownerReference to the `OctobaConfig`

#### Scenario: Shared resources are not managed

- GIVEN a chart-installed cluster
- WHEN the user runs `octoba apply`
- THEN the chart resources are unchanged

### Requirement: Git Credentials

When the config lists `repos`, `octoba apply` SHALL require the `octoba-git` Secret in the config namespace. It SHALL check the Secret has the keys the config's transports need before it writes the `OctobaConfig`.

It SHALL fill only absent keys and MUST NOT overwrite an existing key. It SHALL take values from these options:

* `--git-private-key` — `ssh-privatekey`
* `--git-known-hosts` — `ssh-knownhosts`
* `--github-app-id` — `github-app-id`
* `--github-app-private-key` — `github-app-private-key`

A missing key without its option SHALL fail `octoba apply`. The [controller](octoba-config.md#requirement-controller-reconciliation) SHALL recheck the Secret and report `MissingSecret`.

`octoba delete` SHALL NOT remove the Secret.

#### Scenario: Existing credentials are accepted

- GIVEN an `octoba-git` Secret with the needed keys
- WHEN the user runs `octoba apply`
- THEN the command does not change the Secret

#### Scenario: Missing key fails before the resource

- GIVEN a config with an SSH repo and an `octoba-git` Secret without `ssh-privatekey`
- WHEN the user runs `octoba apply` without `--git-private-key`
- THEN the command exits non-zero
- AND it writes no `OctobaConfig`

#### Scenario: Option fills a missing key

- GIVEN the same missing key and `--git-private-key`
- WHEN the user runs `octoba apply`
- THEN the command fills the key
- AND it writes the `OctobaConfig`

#### Scenario: Known hosts are optional

- GIVEN an SSH repo and no `--git-known-hosts`
- WHEN the user runs `octoba apply`
- THEN the command succeeds without `ssh-knownhosts`

#### Scenario: No repos need credentials

- GIVEN a config without `repos`
- WHEN the user runs `octoba apply`
- THEN the command does not require the `octoba-git` Secret

### Requirement: OpenCode Credentials

`octoba apply` SHALL collect the provider of every effective model in the config and remove repeats. For each provider, it SHALL require a key from `--model-api-key <provider>=<path>` or the existing OpenCode Secret.

It SHALL set each key at `providers.<provider>.settings.apiKey` in an `opencode.json` value.

It SHALL store the value under the `opencode.json` key in an `Opaque` Secret. The Secret name SHALL be `<identifier>-opencode`, truncated to 63 characters. It SHALL carry `app.kubernetes.io/component: opencode` and the repository annotation.

It SHALL set `spec.openCodeSecret` to the Secret name. It SHALL write the Secret before the `OctobaConfig`.

A missing provider key SHALL fail `octoba apply` before it writes the resource. An explicit option SHALL replace and rotate the existing key.

#### Scenario: Existing key is reused

- GIVEN an OpenCode Secret with a key for the provider
- WHEN the user runs `octoba apply` without the option
- THEN the command reuses the key

#### Scenario: Option creates the Secret

- GIVEN no OpenCode Secret and `--model-api-key anthropic=key.txt`
- WHEN the user runs `octoba apply`
- THEN the command writes the Secret
- AND `spec.openCodeSecret` names it

#### Scenario: Missing key fails before the resource

- GIVEN a workflow with a model and no provider key
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero
- AND it writes no `OctobaConfig`

#### Scenario: Option rotates the key

- GIVEN an existing OpenCode Secret
- WHEN the user runs `octoba apply --model-api-key anthropic=new.txt`
- THEN the Secret holds the new key

#### Scenario: No model writes no Secret

- GIVEN a config with no effective model
- WHEN the user runs `octoba apply`
- THEN the command writes no OpenCode Secret
- AND `spec.openCodeSecret` is empty

### Requirement: Delete Command

`octoba delete` SHALL delete the `OctobaConfig` for the repository and wait for its finalizer. It SHALL use the [config context](config.md#requirement-kubernetes-context) unless `--context` is set.

It SHALL remove the OpenCode Secret when it still exists.

It MUST NOT delete:

* Stream subjects
* The `octoba-git` Secret, the `octoba-nats` Secret copies, or the Secrets a config mounts
* The controller Deployment, ServiceAccount, ClusterRole, or the chart RoleBindings
* The webhook gateway
* The cluster ConfigMap
* Workflows already created by triggers

It SHALL accept `--repo` and `--timeout`. `--repo` SHALL default to the Git origin. `--timeout` SHALL default to `2m`.

#### Scenario: Config is deleted

- GIVEN an applied config
- WHEN the user runs `octoba delete`
- THEN the `OctobaConfig` no longer exists
- AND the finalizer removed the consumer
- AND the generated resources are gone
- AND the controller removed the config's webhook route

#### Scenario: Delete is idempotent

- GIVEN a repository without an `OctobaConfig`
- WHEN the user runs `octoba delete`
- THEN the command succeeds

#### Scenario: Shared resources survive

- GIVEN an applied config
- WHEN the user runs `octoba delete`
- THEN the `octoba-git` Secret, `octoba-nats` copies, and chart resources stay
- AND the stream subjects stay
- AND Workflows created by triggers stay
- AND schedule Workflows are removed with their CronWorkflow

### Requirement: Validation and Ordering

`octoba apply` SHALL validate every field, default, mutual exclusion, webhook subject, webhook event, webhook filter, trigger and schedule name, schedule cron expression, schedule field restriction, output, dead-letter subject, Secret, namespace, schema name, schema file, and schema document before it writes the `OctobaConfig`.

A validation failure MUST change no resource.

When validation passes, `octoba apply` SHALL write the Git and OpenCode Secrets first, then the `OctobaConfig`.

The controller SHALL revalidate the CR because it can change without apply.

#### Scenario: Error names the field

- GIVEN a workflow without `command` or `prompt`
- WHEN the user runs `octoba apply`
- THEN the command reports an error naming the workflow field
- AND it writes nothing

#### Scenario: Invalid schema writes nothing

- GIVEN a config with a schema file that does not compile
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the schema
- AND it writes no `OctobaConfig`

#### Scenario: Invalid webhook writes nothing

- GIVEN a config with a webhook subject containing `*`
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the webhook subject
- AND it writes no `OctobaConfig`

#### Scenario: Secrets are written first

- GIVEN a valid config with repos and a model
- WHEN the user runs `octoba apply`
- THEN the `octoba-git` and OpenCode Secrets exist before the controller renders templates

#### Scenario: Controller revalidates

- GIVEN an invalid `OctobaConfig` written without apply
- WHEN the controller reconciles
- THEN it sets `Ready=False` with `reason: Invalid`
