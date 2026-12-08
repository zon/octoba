# Commands Design

## `octoba --version`

Prints the version of the running build.

## Global options

* `--context` — Target this Kubernetes context. It goes before or after the command name.

## `octoba apply`

Reads every `.octoba/*.yaml` config file. It errors if they set different `octobaNamespace` values. It then reads the [cluster config](cluster-config.md) from that namespace and loops through the config files:

* Looks for existing resources with labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Errors if a generated resource already exists by name with a different or missing `part-of` or `instance` label
* Errors if the generated dispatcher ConfigMap would exceed 1 MiB
* Applies the updated resource set
* Deletes any existing resources not in the updated set

It adds stream subjects before it applies workflow resources. It applies every workflow resource before the dispatcher ConfigMap. It deletes removed resources after it updates the dispatcher ConfigMap.

When the dispatcher ConfigMap is too large, the error names the config file and tells the user to split it into multiple `.octoba/*.yaml` files.

`<config>` is the config file name minus its extension. It must be at most 63 characters, because it is a label value. `<repo>` is the repository identifier: `<normalized-path>-<hash>`, for example `zon-octoba-1a2b3c4d`.

`<normalized-path>` is the lowercased repository path, for example `zon/octoba`. Octoba replaces every non-alphanumeric character with `-` and trims leading or trailing `-`. `<hash>` is 8 characters of a hash of the full host and path.

Octoba truncates `<normalized-path>` so the full label value fits 63 characters. It stores the full host and path in the `octoba.io/repo` annotation. The value comes from `--repo`, or from the Git origin when the flag is absent.

`octoba apply` only manages resources with the config's `part-of` and `instance` labels. It never changes a resource's `part-of` label. On a name conflict it errors and leaves the existing resource unchanged.

Shared resources have no `part-of` or `instance` label. The [Helm chart](helm.md) owns the dispatcher resources and the per-namespace access. It also owns the webhook gateway resources when `webhooks.enabled` is true. The dispatcher resources use `app.kubernetes.io/component: common`. The webhook gateway resources use `app.kubernetes.io/component: webhooks` so their selectors do not overlap the dispatcher.

`octoba apply` does not create RoleBindings or the NATS Secret copy. The chart creates them for every namespace in `repoNamespaces`.

When a config lists `repos`, `octoba apply` requires the `octoba-git` Secret in the config's namespace. It checks the Secret has the keys the config's transports need.

When a key is missing, apply errors unless the user passes its option. With the option, it creates or fills the Secret in each repo namespace that needs it before it makes any other change. See [Git Auth](git-auth.md#credentials) and [Repos](config.md#repos).

When any workflow has an effective model, apply renders the OpenCode provider config and stores it in a managed Secret. It compiles the providers from the effective models. It takes each key from `--model-api-key <provider>=<path>` or the existing Secret. It writes the Secret before the WorkflowTemplates and prunes it when no workflow has an effective model. See [OpenCode](opencode.md).

The dispatcher state ConfigMap has `app.kubernetes.io/component: dispatcher-state` and no `part-of` label. [`octoba apply`](#octoba-apply) does not manage it. See [Consumers](consumers.md#state).

`octoba apply` adds each workflow's mapped subject pattern to its `subjects` list and removes repeats.

The dispatcher ConfigMap goes to `octobaNamespace`. WorkflowTemplates and work ConfigMaps go to the namespace from the repository config. `octoba apply` searches both namespaces for existing resources. It requires the chart's `octoba-nats` Secret in each repo namespace.

It merges the top-level and workflow `secrets` lists for each workflow. It checks each mounted Secret exists in the workflow namespace and, for a `destFile` mount, that the named key exists. It errors before it makes any change. See [Secrets](config.md#secrets).

`octoba apply` adds the missing subjects to the stream. See [Cluster Config](cluster-config.md#stream) for the stream update rules. It rejects a dead-letter subject that does not meet the [Dead Letter](dead-letter.md#subject) rules.

It records the stream creation time and each subject pattern's activation sequence in the dispatcher ConfigMap. When the stream creation time differs from the recorded value, it resets every pattern's sequence. See [Config](config.md#workflows) for the sequence rules and [Consumers](consumers.md#start-position) for the start position.

It sets each WorkflowTemplate's `ttlStrategy.secondsAfterCompletion` from the workflow `ttl` or `limits.workflowTTL`.

* `--repo` — Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--git-private-key` — Path to the SSH private key for a missing `octoba-git` Secret
* `--git-known-hosts` — Path to the known hosts file for a missing `octoba-git` Secret
* `--github-app-id` — GitHub App ID for a missing `octoba-git` Secret
* `--github-app-private-key` — Path to the GitHub App PEM private key for a missing `octoba-git` Secret
* `--model-api-key <provider>=<path>` — API key for an OpenCode provider. Repeat for each provider
* `--nats-url` — NATS URL for the command's connection. Defaults to the cluster config

Apply needs each Git option for a missing key. The known hosts option is optional.

`--nats-url` changes only the command's connection. Apply still writes the cluster config URL into the resources it renders. Use it to connect through a local port-forward when the cluster config URL is only reachable inside the cluster.

## `octoba delete`

Removes the resources that [`octoba apply`](#octoba-apply) created for a repository:

* The dispatcher ConfigMap and the dispatcher state ConfigMap in `octobaNamespace`
* The consumer in the [cluster config](cluster-config.md) stream
* The WorkflowTemplates and work ConfigMaps in each repo namespace
* The OpenCode Secret in each repo namespace

It does not delete:

* The dispatcher Deployment, dispatcher ServiceAccount, dispatcher ClusterRole, workflow ClusterRole, or Octoba RoleBinding
* The per-namespace RoleBindings and the `octoba-nats` Secret copy
* The webhook gateway
* The cluster ConfigMap
* The stream update lease
* The source Secrets, the `octoba-git` Secrets, and the Secrets a config mounts
* Workflows already created

It does not remove stream subjects.

`octoba delete` reads `.octoba/*.yaml` to find `octobaNamespace` and the repo namespaces. It errors if the config files set conflicting `octobaNamespace` values. It deletes resources with `app.kubernetes.io/managed-by: Octoba` and `app.kubernetes.io/part-of: <repo>`. With `--config`, it also filters on `app.kubernetes.io/instance: <config>`. Without `--config`, it deletes every config file for the repository.

It deletes the dispatcher ConfigMap first, then the state ConfigMap, the consumer, and the remaining resources. It reads the [cluster config](cluster-config.md) to delete the consumer.

The dispatcher also deletes the consumer and the state ConfigMap when it sees the ConfigMap deletion.

* `--repo` — Repository host and path, for example `github.com/zon/octoba`. Defaults to the Git origin
* `--config` — Delete only this config file. Defaults to every config file
* `--nats-url` — NATS URL for the command's connection. Defaults to the cluster config

## `octoba bootstrap`

Checks the NATS Secret and stream against the [cluster config](cluster-config.md) requirements. It changes no Kubernetes resource. Run it before installing or upgrading the [Helm chart](helm.md).

It fails when:

* The Secret has keys for more than one auth method.
* The server is older than 2.10.
* The stream does not exist or does not use `limits` retention.
* The stream limits do not cover `dispatchTimeout`.

* `--namespace | -n` — Namespace holding the NATS Secret. Defaults to `octoba`
* `--nats-url` — NATS URL
* `--nats-secret` — Existing Secret holding NATS credentials and TLS files. Defaults to `nats`
* `--nats-stream` — Name of the JetStream stream carrying application messages. Defaults to `octoba`
* `--dispatch-timeout` — Deadline for dispatch. Defaults to `1h`

## `octoba validate <subject> <file>`

Reads `<file>`, or standard input when `<file>` is `-`. It checks JSON syntax, subject syntax, and that the content fits `limits.natsPayload`. It reads the limit from the environment or the [cluster config](cluster-config.md). It does not connect to NATS.

Workflows can validate an output file before publishing it. [`octoba work`](#octoba-work) makes the command available in the work step.

## `octoba dispatcher`

Runs the cluster-wide dispatcher service. It uses `nats.stream` from the [cluster config](cluster-config.md). [`octoba apply`](#octoba-apply) generates the ConfigMaps. See [Consumers](consumers.md) and [Argo Workflows](argo.md#dispatcher).

## `octoba gateway`

Runs the webhook gateway. The [Helm chart](helm.md#webhooks) deploys it. See [Webhooks](webhooks.md#command) for its config, secret, and environment inputs.

Users do not normally run it by hand.

## `octoba work`

Runs one work step. [`octoba apply`](#octoba-apply) generates the WorkflowTemplate and work ConfigMap that run it. It gives the workflow command an installation token for authenticated `gh` commands. See [Work](work.md), [Git Auth](git-auth.md#commands), and [Dead Letter](dead-letter.md).

Users do not normally run it by hand.

## `octoba webhooks`

Adds the webhook subjects from the `webhooks` ConfigMap to the [cluster config](cluster-config.md) stream. It changes no Kubernetes resource. The [Helm chart](helm.md#webhooks) deploys the gateway and writes the ConfigMap when `webhooks.enabled` is true.

The command reads the repo list from the `webhooks.yaml` key. See [Webhooks Config](webhooks-config.md). It checks that the TLS Secret and repo Secrets exist. It adds each repo and event subject under the stream lease. See [Cluster Config](cluster-config.md#stream) for the lease and subject rules.

* `--namespace | -n` — Namespace holding the cluster config and `webhooks` ConfigMap. Defaults to `octoba`
* `--nats-url` — NATS URL for the command's connection. Defaults to the cluster config
