# Repository Apply Specification

## Purpose

Apply and delete the repository-specific Kubernetes and NATS resources for a repository's `.octoba/*.yaml` config files. The Helm chart owns the shared resources. See [Commands Design](../docs/design/commands.md#octoba-apply), [Argo Workflows Design](../docs/design/argo.md), [Consumers Design](../docs/design/consumers.md), [Cluster Config Design](../docs/design/cluster-config.md), and [Helm Design](../docs/design/helm.md).

## Requirements

### Requirement: Apply Command

`octoba apply` SHALL apply every config file in the repository config set. It SHALL read the cluster config from the shared Octoba namespace and use it for the stream, limits, and rendered NATS connection.

It SHALL accept `--context`, `--repo`, `--git-private-key`, `--git-known-hosts`, `--github-app-id`, `--github-app-private-key`, `--model-api-key`, and `--nats-url`. The repository identity SHALL come from `--repo` when set, otherwise from the Git origin.

`--nats-url` SHALL override the cluster config URL for the command's own connection. Apply MUST render the cluster config URL into the resources it writes.

Apply MUST validate every config file, read the existing resources, and render the complete resource set before it changes a resource. A config or cluster config error MUST exit non-zero and leave every resource unchanged.

#### Scenario: Every config file is applied

- GIVEN a chart-installed cluster and a repository with `.octoba/orders.yaml` and `.octoba/billing.yaml`
- WHEN the user runs `octoba apply`
- THEN the resources for both config files exist
- AND each resource carries the identity of its own config file

#### Scenario: NATS URL override

- GIVEN a cluster config URL that is only reachable inside the cluster
- WHEN the user runs `octoba apply --nats-url nats://127.0.0.1:14222`
- THEN apply connects to `nats://127.0.0.1:14222`
- AND the rendered resources use the cluster config URL

#### Scenario: Missing cluster config

- GIVEN no cluster config in the shared Octoba namespace
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the namespace
- AND it creates or changes no resource

#### Scenario: Invalid config changes nothing

- GIVEN a config set where one config file is invalid
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the file and field
- AND no resource is created or changed

### Requirement: Resource Ownership

Every resource that apply creates MUST carry `app.kubernetes.io/managed-by: Octoba`, `app.kubernetes.io/part-of: <repo>`, `app.kubernetes.io/instance: <config>`, and the `octoba.io/repo` annotation with the full repository host and path. `<repo>` and `<config>` are the values defined by the [Config](config.md#requirement-repository-identity) and [Config](config.md#requirement-repository-config-discovery) specifications.

Apply SHALL manage only resources with its own `part-of` and `instance` labels. It MUST NOT change a resource's `part-of` label. When a generated resource name already exists with a different or missing `part-of` or `instance` label, apply MUST exit non-zero and leave that resource unchanged.

Shared resources carry `app.kubernetes.io/component: common` and no `part-of` or `instance` label. The Helm chart owns them, including the per-namespace RoleBindings and `octoba-nats` Secret copies. Dispatcher state ConfigMaps carry `app.kubernetes.io/component: dispatcher-state` and no `part-of` label. Neither belongs to the apply resource set.

#### Scenario: Resource labels

- GIVEN a valid apply of `.octoba/orders.yaml`
- WHEN the generated resources are read
- THEN each carries the managed-by, part-of, and instance labels
- AND each carries the repository annotation

#### Scenario: Name conflict with another repository

- GIVEN an existing resource with the generated name and a different `part-of` label
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the resource
- AND the existing resource is unchanged

#### Scenario: Name conflict with a missing label

- GIVEN an existing resource with the generated name and no `instance` label
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the resource
- AND the existing resource is unchanged

#### Scenario: Shared resources are not managed

- GIVEN a chart-installed cluster with the shared dispatcher resources
- WHEN the user runs `octoba apply`
- THEN the shared resources are unchanged

#### Scenario: Per-namespace shared resources are not managed

- GIVEN the chart created the dispatcher RoleBinding, workflow RoleBinding, and `octoba-nats` Secret in a repo namespace
- WHEN the user runs `octoba apply`
- THEN those resources are unchanged

#### Scenario: Dispatcher state is not managed

- GIVEN a dispatcher state ConfigMap for the repository
- WHEN the user runs `octoba apply`
- THEN the state ConfigMap is unchanged

### Requirement: Resource Set

For each config file, apply SHALL generate:

* one dispatcher ConfigMap in the Octoba namespace with `app.kubernetes.io/component: dispatcher`
* one WorkflowTemplate and one work ConfigMap for each workflow in the config file's namespace
* one OpenCode Secret in the config file's namespace when any workflow has an effective model

Apply SHALL require the workflow namespace to be one the chart installed access for and the `octoba-nats` Secret to exist there.

Each effective Secret mount SHALL name a Secret that exists in the workflow namespace. For a `destFile` mount, the Secret MUST hold the key named by the file's base name. A missing Secret or key MUST fail before apply changes any resource.

The WorkflowTemplate name MUST be the workflow name. The work ConfigMap name MUST be `<workflow-name>-work` and carry `app.kubernetes.io/component: work`.

The OpenCode Secret name MUST include the repository identifier and the config name, MUST be deterministic, and MUST be at most 63 characters. It MUST carry `app.kubernetes.io/component: opencode`.

The dispatcher ConfigMap name MUST include the repository identifier and the config name, MUST be deterministic, and MUST be at most 63 characters. Two config files MUST produce distinct names.

#### Scenario: Complete resource set

- GIVEN `.octoba/orders.yaml` with two workflows in namespace `orders`
- WHEN the user runs `octoba apply`
- THEN the Octoba namespace holds one dispatcher ConfigMap
- AND namespace `orders` holds two WorkflowTemplates and two work ConfigMaps

#### Scenario: Workflow resource names

- GIVEN a workflow named `orders-created`
- WHEN the user runs `octoba apply`
- THEN its WorkflowTemplate is named `orders-created`
- AND its work ConfigMap is named `orders-created-work`

#### Scenario: OpenCode resource

- GIVEN a config file with a workflow that has an effective model
- WHEN the user runs `octoba apply`
- THEN the namespace holds one OpenCode Secret
- AND the Secret carries `app.kubernetes.io/component: opencode`

#### Scenario: No OpenCode model

- GIVEN every workflow without an effective model
- WHEN the user runs `octoba apply`
- THEN the namespace holds no OpenCode Secret

#### Scenario: Missing shared Secret

- GIVEN a repo namespace without the chart's `octoba-nats` Secret
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the Secret
- AND it changes no resource

#### Scenario: Missing mounted Secret

- GIVEN a workflow that mounts a Secret that does not exist in its namespace
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the workflow and Secret
- AND it changes no resource

#### Scenario: Missing mounted key

- GIVEN a `destFile` mount for a Secret without the key named by the file's base name
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the Secret and key
- AND it changes no resource

#### Scenario: Several workflow namespaces

- GIVEN a config file whose workflows run in `orders` and `billing`
- WHEN the user runs `octoba apply`
- THEN each namespace holds its own WorkflowTemplates and work ConfigMaps

#### Scenario: Two config files

- GIVEN `.octoba/orders.yaml` and `.octoba/billing.yaml`
- WHEN the user runs `octoba apply`
- THEN each config file has its own dispatcher ConfigMap
- AND their names differ

### Requirement: Git Credentials

When a config file has a non-empty `repos` list, apply MUST require the `octoba-git` Secret in that config file's namespace. One Secret SHALL serve every repository and config in the namespace.

The Secret MUST have `ssh-privatekey` when any repo uses SSH. It MUST have `github-app-id` and `github-app-private-key` when any repo uses HTTPS. It MAY have `ssh-knownhosts`.

When a required key is missing, apply MUST fail before it changes any resource unless the matching option is set. `--git-private-key` fills `ssh-privatekey`, `--git-known-hosts` fills `ssh-knownhosts`, `--github-app-id` fills `github-app-id`, and `--github-app-private-key` fills `github-app-private-key`. Apply SHALL create or fill the Secret in each repo namespace that needs it. It MUST fill only absent keys and MUST NOT change a key that exists.

An SSH-only Secret SHALL use type `kubernetes.io/ssh-auth`. A Secret with GitHub App keys SHALL use type `Opaque`.

Apply MUST NOT resolve installation IDs or call the GitHub API.

Apply MUST NOT label or manage the Secret. Delete MUST NOT remove it.

#### Scenario: Existing SSH credentials are accepted

- GIVEN a config file with an SSH repo
- AND an `octoba-git` Secret with `ssh-privatekey` in its namespace
- WHEN the user runs `octoba apply`
- THEN the command succeeds
- AND the Secret is unchanged

#### Scenario: Existing app credentials are accepted

- GIVEN a config file with an HTTPS repo
- AND an `octoba-git` Secret with `github-app-id` and `github-app-private-key` in its namespace
- WHEN the user runs `octoba apply`
- THEN the command succeeds
- AND the Secret is unchanged

#### Scenario: Mixed credentials are accepted

- GIVEN a config file with an SSH repo and an HTTPS repo
- AND an `octoba-git` Secret with `ssh-privatekey`, `github-app-id`, and `github-app-private-key`
- WHEN the user runs `octoba apply`
- THEN the command succeeds
- AND the Secret is unchanged

#### Scenario: Missing Secret fails before changes

- GIVEN a config file with an SSH repo
- AND no `octoba-git` Secret
- WHEN the user runs `octoba apply` without `--git-private-key`
- THEN the command exits non-zero with an error naming the namespace, Secret, key, and `--git-private-key`
- AND it changes no resource

#### Scenario: Missing SSH key fails before changes

- GIVEN a config file with an SSH repo
- AND an `octoba-git` Secret without `ssh-privatekey`
- WHEN the user runs `octoba apply` without `--git-private-key`
- THEN the command exits non-zero with an error naming the Secret, key, and `--git-private-key`
- AND it changes no resource

#### Scenario: Missing app ID fails before changes

- GIVEN a config file with an HTTPS repo
- AND an `octoba-git` Secret without `github-app-id`
- WHEN the user runs `octoba apply` without `--github-app-id`
- THEN the command exits non-zero with an error naming the Secret, key, and `--github-app-id`
- AND it changes no resource

#### Scenario: Missing app key fails before changes

- GIVEN a config file with an HTTPS repo
- AND an `octoba-git` Secret without `github-app-private-key`
- WHEN the user runs `octoba apply` without `--github-app-private-key`
- THEN the command exits non-zero with an error naming the Secret, key, and `--github-app-private-key`
- AND it changes no resource

#### Scenario: SSH credentials are created

- GIVEN a config file with an SSH repo and no `octoba-git` Secret
- WHEN the user runs `octoba apply --git-private-key <path>`
- THEN the namespace holds an `octoba-git` Secret of type `kubernetes.io/ssh-auth`
- AND the Secret holds the file contents under `ssh-privatekey`
- AND it has no `ssh-knownhosts` key

#### Scenario: App credentials are created

- GIVEN a config file with an HTTPS repo and no `octoba-git` Secret
- WHEN the user runs `octoba apply --github-app-id <id> --github-app-private-key <path>`
- THEN the namespace holds an `octoba-git` Secret of type `Opaque`
- AND the Secret holds the app ID and private key

#### Scenario: Known hosts are optional

- GIVEN a config file with an SSH repo and no `octoba-git` Secret
- WHEN the user runs `octoba apply --git-private-key <path> --git-known-hosts <path>`
- THEN the Secret holds the known hosts file contents under `ssh-knownhosts`

#### Scenario: Complete credentials are unchanged

- GIVEN an `octoba-git` Secret with `ssh-privatekey`
- WHEN the user runs `octoba apply --git-private-key <path>`
- THEN the Secret is unchanged

#### Scenario: Only missing keys are filled

- GIVEN an `octoba-git` Secret with `ssh-privatekey`
- AND a config file with an SSH repo and an HTTPS repo
- WHEN the user runs `octoba apply --github-app-id <id> --github-app-private-key <path>`
- THEN the Secret keeps its `ssh-privatekey`
- AND it gains `github-app-id` and `github-app-private-key`

#### Scenario: No repositories need credentials

- GIVEN every config file without `repos`
- WHEN the user runs `octoba apply`
- THEN the command does not require an `octoba-git` Secret

#### Scenario: Several namespaces get credentials

- GIVEN config files with HTTPS repos in namespaces `orders` and `billing`
- AND neither namespace holds `octoba-git`
- WHEN the user runs `octoba apply --github-app-id <id> --github-app-private-key <path>`
- THEN both namespaces hold the Secret

### Requirement: OpenCode Credentials

Apply SHALL collect the provider of each workflow's effective model in a config file and remove repeats. Each provider SHALL require an API key from the existing OpenCode Secret or from `--model-api-key <provider>=<path>`.

`--model-api-key` SHALL name a provider and a path to a file with the key. It MAY be repeated. An option SHALL serve every config file that uses the provider.

Apply SHALL render a JSON OpenCode config. It SHALL set each key at `providers.<provider>.settings.apiKey`. It SHALL store the config under the `opencode.json` key in an `Opaque` Secret.

An explicit option SHALL replace the key in the existing Secret. Without an option, apply SHALL reuse the existing key. A missing key MUST fail before apply changes any resource.

Apply MUST NOT require an API key in the repository config. Apply MUST NOT write one to a work ConfigMap, a command, an argument, or output. Apply MUST NOT require a key when no workflow has an effective model.

Apply SHALL create, update, and prune the Secret with the config file. Delete SHALL remove it.

#### Scenario: Existing key is reused

- GIVEN a config file with an effective model for provider `anthropic`
- AND an OpenCode Secret with an `anthropic` key
- WHEN the user runs `octoba apply` without `--model-api-key`
- THEN the Secret keeps the key
- AND apply succeeds

#### Scenario: Key from the option creates the Secret

- GIVEN a config file with an effective model for provider `anthropic`
- AND no OpenCode Secret
- WHEN the user runs `octoba apply --model-api-key anthropic=<path>`
- THEN the namespace holds an `Opaque` Secret with the `opencode.json` key
- AND the rendered OpenCode config holds the key at `providers.anthropic.settings.apiKey`

#### Scenario: Several providers

- GIVEN workflows with effective models for providers `anthropic` and `openai`
- WHEN the user runs `octoba apply` with a key option for each provider
- THEN the Secret holds both keys

#### Scenario: Missing key fails before changes

- GIVEN a config file with an effective model for provider `anthropic`
- AND no OpenCode Secret for the provider
- WHEN the user runs `octoba apply` without its `--model-api-key`
- THEN the command exits non-zero with an error naming the provider and option
- AND it changes no resource

#### Scenario: Explicit option rotates the key

- GIVEN an OpenCode Secret with a key for provider `anthropic`
- WHEN the user runs `octoba apply --model-api-key anthropic=<path>`
- THEN the rendered OpenCode config holds the key from the file

#### Scenario: Provider is removed

- GIVEN an OpenCode Secret with keys for `anthropic` and `openai`
- WHEN the config removes every model that uses `openai` and the user applies it
- THEN the Secret keeps the `anthropic` key
- AND it holds no `openai` key

#### Scenario: Secret contents

- GIVEN a config file with an effective model for provider `anthropic`
- WHEN the user runs `octoba apply --model-api-key anthropic=<path>`
- THEN the `opencode.json` data holds the provider key
- AND it holds no repository config or work ConfigMap data

### Requirement: Prompt Rendering

For a workflow with `prompt`, apply SHALL store command `opencode run` and arguments in the work ConfigMap. It SHALL place `--model <effective-model>` before the prompt when the workflow has an effective model. It SHALL place the prompt as one argument. Without an effective model, the arguments SHALL hold only the prompt.

For a workflow with `command`, apply SHALL use the command and `args` unchanged. A prompt MAY contain input mapping, which `octoba work` resolves.

#### Scenario: Root model is used

- GIVEN a config file with a root model
- AND a prompt workflow without its own model
- WHEN the work ConfigMap is read
- THEN its command is `opencode run`
- AND its arguments are `--model <root-model> <prompt>`

#### Scenario: Workflow model overrides the root model

- GIVEN a config file with a root model
- AND a prompt workflow with its own model
- WHEN the work ConfigMap is read
- THEN its arguments use the workflow model

#### Scenario: Prompt without a model

- GIVEN a prompt workflow without an effective model
- WHEN the work ConfigMap is read
- THEN its command is `opencode run`
- AND its arguments hold the prompt only

#### Scenario: Prompt mapping is kept

- GIVEN a prompt that contains an input mapping
- WHEN the work ConfigMap is read
- THEN the prompt argument keeps the mapping

#### Scenario: Command workflow is unchanged

- GIVEN a workflow with `command` and `args`
- WHEN the work ConfigMap is read
- THEN its command and arguments are unchanged

### Requirement: Rendered Workflow Resources

A WorkflowTemplate SHALL run one container with the workflow image. The container SHALL run `octoba work` from `PATH`, mount the workflow's work ConfigMap, the `octoba-nats` Secret, and an emptyDir at `/workspace`, and set `ttlStrategy.secondsAfterCompletion` from the effective workflow TTL. When the config file has a non-empty `repos` list, it SHALL also mount the `octoba-git` Secret at `/etc/octoba/git`. When any workflow in the config file has an effective model, it SHALL also mount the OpenCode Secret key `opencode.json` at `/etc/opencode/opencode.json` read-only. It SHALL mount each effective Secret mount read-only at its resolved destination. It SHALL give each Secret volume a unique name derived from the Secret name, so it cannot collide with another volume. It SHALL NOT add an init container.

It SHALL set the retry limit to one less than the workflow's dead-letter `attempts`. A workflow without a dead letter MUST run once. It SHALL set `retryPolicy: OnFailure` and the expression `asInt(lastRetry.exitCode) != 3`.

When the workflow sets `mutex`, the WorkflowTemplate SHALL set `synchronization.mutexes` to that name. Otherwise it SHALL omit `synchronization`.

The work ConfigMap SHALL hold the workflow command, arguments, repo list, outputs, dead-letter subject and attempts, and output file settings the work step needs. The repo list SHALL hold each repo's `githubInstallationId` when set. The ConfigMap MUST NOT hold Secret data. The `octoba-nats` Secret SHALL be the chart's copy of the cluster config Secret.

#### Scenario: Template runs and mounts the work step

- GIVEN a valid workflow
- WHEN the WorkflowTemplate is read
- THEN its step runs one container with the workflow image
- AND its step runs `octoba work`
- AND it has no init container
- AND it mounts the work ConfigMap, the `octoba-nats` Secret, and an emptyDir at `/workspace`
- AND it does not mount the `octoba-git` Secret when the config has no repos

#### Scenario: Template mounts git credentials

- GIVEN a config file with a non-empty `repos` list
- WHEN the WorkflowTemplate is read
- THEN it mounts the `octoba-git` Secret at `/etc/octoba/git`

#### Scenario: Template mounts OpenCode credentials

- GIVEN a config file with a workflow that has an effective model
- WHEN the WorkflowTemplate is read
- THEN it mounts the OpenCode Secret key `opencode.json` at `/etc/opencode/opencode.json` read-only

#### Scenario: Template omits OpenCode credentials

- GIVEN a config file with no effective model
- WHEN the WorkflowTemplate is read
- THEN it does not mount the OpenCode Secret

#### Scenario: Template mounts secret credentials

- GIVEN a workflow with a top-level Secret mount and a workflow Secret mount
- WHEN the WorkflowTemplate is read
- THEN it mounts both Secrets read-only at their resolved destinations
- AND every Secret volume has a unique name

#### Scenario: Single key mount

- GIVEN a `destFile` mount at `/run/secrets/token`
- WHEN the WorkflowTemplate is read
- THEN the mount uses the Secret key `token`

#### Scenario: Workflow TTL

- GIVEN a workflow with `ttl: 24h`
- WHEN the WorkflowTemplate is read
- THEN `ttlStrategy.secondsAfterCompletion` is 86400
- AND a workflow without `ttl` uses `limits.workflowTTL`

#### Scenario: Dead-letter retries

- GIVEN a workflow with a dead letter whose `attempts` is 3
- WHEN the WorkflowTemplate is read
- THEN its retry limit is 2
- AND `retryPolicy` is `OnFailure`
- AND the retry expression accepts only exit code 3 as non-retryable

#### Scenario: No dead letter

- GIVEN a workflow without a dead letter
- WHEN the WorkflowTemplate is read
- THEN its retry limit is 0

#### Scenario: Workflow mutex

- GIVEN a workflow with `mutex: orders-deploy`
- WHEN the WorkflowTemplate is read
- THEN `synchronization.mutexes` holds `orders-deploy`

#### Scenario: No workflow mutex

- GIVEN a workflow without `mutex`
- WHEN the WorkflowTemplate is read
- THEN it has no `synchronization`

#### Scenario: Work ConfigMap contents

- GIVEN a workflow with a command, arguments, repos, outputs, and a dead letter
- WHEN the work ConfigMap is read
- THEN it holds the command and arguments
- AND it holds the repo list
- AND it holds each output's subject and file path
- AND it holds the dead-letter subject and attempts
- AND it holds no Secret data

#### Scenario: Work ConfigMap holds installation IDs

- GIVEN a workflow with an HTTPS repo that sets `githubInstallationId`
- WHEN the work ConfigMap is read
- THEN the repo entry holds the installation ID

### Requirement: Dispatcher ConfigMap

Apply SHALL write one dispatcher ConfigMap per config file to the Octoba namespace. It SHALL hold, for each workflow, the workflow name, target namespace, subject patterns with their activation sequences, and dead-letter subject. It SHALL also hold the stream creation time.

The ConfigMap MUST fit the Kubernetes 1 MiB size limit. When it would not, apply MUST exit non-zero with an error naming the config file and telling the user to split the config into multiple `.octoba/*.yaml` files. No resource MUST change.

#### Scenario: Dispatcher ConfigMap contents

- GIVEN `.octoba/orders.yaml` with a workflow that has a subject pattern and a dead letter
- WHEN the dispatcher ConfigMap is read
- THEN it holds the workflow name, target namespace, pattern and activation sequence, and dead-letter subject
- AND it holds the stream creation time

#### Scenario: ConfigMap exceeds the size limit

- GIVEN a config file whose dispatcher ConfigMap would exceed 1 MiB
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the config file
- AND the error tells the user to split the file
- AND no resource is created or changed

### Requirement: Apply Order and Pruning

Apply SHALL update the stream subjects before it changes any workflow resource. It SHALL apply every workflow resource before the dispatcher ConfigMap. It SHALL write the OpenCode Secret before the WorkflowTemplates that mount it. It SHALL delete removed managed resources only after it updates the dispatcher ConfigMap.

A failed stream update MUST leave the workflow resources and dispatcher ConfigMap unchanged. A failed workflow resource or dispatcher ConfigMap change MUST leave the stream subjects in place.

Reapplying SHALL converge on the config. A managed resource that the config no longer generates MUST be deleted. Apply MUST NOT delete an unmanaged resource.

#### Scenario: Stream failure leaves resources unchanged

- GIVEN a stream that rejects a subject
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero
- AND the workflow resources and dispatcher ConfigMap are unchanged

#### Scenario: Removed resources are pruned

- GIVEN a config file that removed one of its workflows
- WHEN the user applies the updated config
- THEN the removed workflow's WorkflowTemplate and work ConfigMap are deleted
- AND the resource for the remaining workflow stays

#### Scenario: OpenCode Secret is pruned

- GIVEN an applied config file with an effective model
- WHEN the config removes every model and the user applies it
- THEN the OpenCode Secret is deleted

#### Scenario: Reapply converges

- GIVEN an applied config file
- WHEN the user runs `octoba apply` again without changing the file
- THEN every managed resource keeps its name and contents
- AND no new resource appears

#### Scenario: Unmanaged resources survive

- GIVEN a resource with the same labels as the config but no managed-by label
- WHEN the user runs `octoba apply`
- THEN the resource is not deleted

### Requirement: Stream Subjects

Apply SHALL add the missing subjects to the cluster config stream before it applies resources:

* every subject pattern that triggers a workflow
* every output subject
* every dead-letter subject

It MUST NOT remove a subject. It MUST reject a dead-letter subject that does not meet the [Dead Letter Design](../docs/design/dead-letter.md#subject) rules. It MUST fail when the stream rejects a subject or pattern, including when another stream already captures it.

Apply SHALL hold a Kubernetes Lease named `octoba-stream-<hash>` in the Octoba namespace while it reads, updates, and writes the stream configuration. The hash MUST use the stream name. Apply SHALL wait for the lease and MUST fail when it cannot acquire it in time. It needs `create`, `get`, `update`, and `delete` on the lease.

#### Scenario: Workflow, output, and dead-letter subjects are added

- GIVEN a stream that lacks `orders.created`, `orders.reviewed`, and `orders.failed`
- AND a workflow with that subject pattern, output, and dead letter
- WHEN the user runs `octoba apply`
- THEN the stream subject list holds all three

#### Scenario: Existing subjects are kept once

- GIVEN a stream subject list that already holds a workflow subject pattern
- WHEN the user runs `octoba apply`
- THEN the pattern appears once
- AND the other subjects are unchanged

#### Scenario: Subjects are never removed

- GIVEN an applied config file whose stream subjects were added
- WHEN the config file removes a subject and the user applies it
- THEN the stream still holds the removed subject

#### Scenario: Invalid dead-letter subject

- GIVEN a dead-letter subject with a wildcard
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the subject
- AND it changes no resource

#### Scenario: Stream rejects a subject

- GIVEN a subject that another stream captures
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the subject
- AND it applies no workflow resource

#### Scenario: Lease is held while updating

- GIVEN another command holds the stream update lease
- WHEN the user runs `octoba apply`
- THEN apply waits before it reads the stream
- AND it releases the lease after it writes the stream

#### Scenario: Lease cannot be acquired

- GIVEN another command holds the stream update lease until after the wait time
- WHEN the user runs `octoba apply`
- THEN the command exits non-zero with an error naming the lease
- AND it changes no resource

### Requirement: Activation Sequences

Apply SHALL record the stream creation time and each workflow pattern's activation sequence in the dispatcher ConfigMap. An unchanged pattern keeps its sequence. A new or changed pattern starts at the next stream sequence. When the stream creation time differs from the recorded time, apply MUST reset every pattern to the next stream sequence.

See [Config](config.md#requirement-subject-patterns) for the pattern matching and sequence rules and [Consumers Design](../docs/design/consumers.md#start-position) for how the dispatcher uses them.

#### Scenario: First apply records the stream epoch

- GIVEN a stream created at `2026-12-02T12:00:00Z` with next sequence 101
- WHEN the user applies a new pattern
- THEN the dispatcher ConfigMap records that epoch
- AND the pattern's activation sequence is 101

#### Scenario: Unchanged pattern keeps its sequence

- GIVEN an applied pattern with activation sequence 101
- WHEN the user applies the same config at next sequence 150
- THEN the pattern's activation sequence is still 101

#### Scenario: Changed pattern gets a new sequence

- GIVEN an applied pattern with activation sequence 101
- WHEN the user changes the pattern at next sequence 150
- THEN the new pattern's activation sequence is 150
- AND the old pattern is gone

#### Scenario: Recreated stream resets sequences

- GIVEN an applied config whose dispatcher ConfigMap records an older stream creation time
- WHEN the stream is recreated and the user applies the config at next sequence 1
- THEN every pattern's activation sequence is 1
- AND the dispatcher ConfigMap records the new stream creation time

### Requirement: Delete Command

`octoba delete` SHALL remove the resources apply created for a repository. It SHALL read the repository config set for the Octoba namespace and the workflow namespaces, and the cluster config for the stream. It SHALL accept `--context`, `--repo`, `--config`, and `--nats-url`. `--nats-url` SHALL override the cluster config URL for the command's own connection.

It SHALL delete in this order:

1. the dispatcher ConfigMap
2. the dispatcher state ConfigMap
3. the consumer
4. the WorkflowTemplates, work ConfigMaps, and OpenCode Secrets

It SHALL select the WorkflowTemplates, work ConfigMaps, and OpenCode Secrets by `app.kubernetes.io/managed-by: Octoba` and `app.kubernetes.io/part-of: <repo>`. It SHALL find the dispatcher ConfigMap, state ConfigMap, and consumer by the names derived from the repository identifier and config name. With `--config`, it SHALL also select `app.kubernetes.io/instance: <config>` and delete only that config file. Without `--config`, it SHALL delete every config file of the repository.

Delete MUST succeed when a resource is already absent. It MUST NOT remove stream subjects. It MUST NOT delete shared resources, the per-namespace RoleBindings, the `octoba-nats` Secret copies, the `octoba-git` Secrets, the Secrets a workflow mounts, the source Secret, or Workflows already created.

#### Scenario: Repository resources are deleted

- GIVEN an applied repository with an OpenCode Secret
- WHEN the user runs `octoba delete`
- THEN the dispatcher ConfigMap, state ConfigMap, consumer, WorkflowTemplates, work ConfigMaps, and OpenCode Secret are gone

#### Scenario: One config file is deleted

- GIVEN an applied repository with two config files
- WHEN the user runs `octoba delete --config orders`
- THEN only the resources for the `orders` config file are gone
- AND the other config file's resources remain

#### Scenario: Delete is idempotent

- GIVEN a repository whose resources are already absent
- WHEN the user runs `octoba delete`
- THEN the command exits successfully
- AND it changes no other resource

#### Scenario: Shared resources and workflows are kept

- GIVEN an applied repository with a running Workflow
- WHEN the user runs `octoba delete`
- THEN the dispatcher Deployment, ServiceAccount, ClusterRoles, RoleBindings, cluster ConfigMap, per-namespace RoleBindings, `octoba-nats` Secret copies, `octoba-git` Secrets, mounted Secrets, stream update lease, and source Secret remain
- AND the running Workflow remains

#### Scenario: Stream subjects are kept

- GIVEN an applied repository whose stream subjects were added
- WHEN the user runs `octoba delete`
- THEN the stream subject list is unchanged
