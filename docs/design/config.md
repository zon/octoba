# Config Design

`.octoba/config.yaml` repository config schema. Most properties are optional. The schema is easy to write. [`octoba apply`](commands.md#octoba-apply) converts it to the rigid [`OctobaConfig`](octoba-config.md).

```yaml
context: string         # Kubernetes context for apply and delete
namespace: string       # required
octobaNamespace: string # default: octoba
image: <image>          # default image
model: string           # default OpenCode model
deadLetter: <subject | <dead-letter>> # default for every workflow
secrets: [<secret>]     # mounts on every workflow
repos: [<repo>]
workflows:
  <subject-pattern>: <workflow>
```

* `context` — Sets the Kubernetes context for [`octoba apply`](commands.md#octoba-apply) and [`octoba delete`](commands.md#octoba-delete). `--context` overrides it. Without either, the commands use the current kubeconfig context. The value stays local and is not part of the `OctobaConfig`
* `namespace` — Sets the namespace the workflows run in. It must be in the [Helm chart](helm.md)'s `repoNamespaces`
* `octobaNamespace` — Where to find the cluster-wide Octoba namespace. The controller lives here. It is the chart release namespace. Defaults to `octoba`
* `<image>` — Defines the default container [image](#image) for each workflow
* `model` — Sets the default OpenCode model for every workflow. See [Model](#model)
* `deadLetter` — Default settings for messages a workflow cannot process. See [Dead Letter](#dead-letter)
* `secrets` — Mounts Secrets on every workflow. A workflow can add or override a mount. See [Secrets](#secrets)
* `<repo>` — Lists Git repositories the work step clones before it runs the workflow command. See [Repos](#repos)
* `<workflows>` — Maps a NATS subject pattern to a [workflow](#workflows)

Each repository has one config file. The [repository identifier](commands.md#octoba-apply) names the `OctobaConfig` and prefixes the default workflow names.

## Shorthands

The authoring schema accepts a string where an object is also valid.

* `<image>` — `repository:tag`, or an [image](#image) object
* `<subject>` — A dead-letter subject, or a [dead-letter](#dead-letter) object
* `<secret>` — A Secret name, or a [secret](#secrets) object
* `<repo>` — A repository URI, or a [repo](#repos) object
* Output — An output subject, or an [output](#output) object

The `OctobaConfig` uses the object form. [`octoba apply`](commands.md#octoba-apply) expands the shorthands.

## Image

The image sets the container image a workflow uses.

```yaml
image: ghcr.io/zon/octoba:1.2.3
```

A tag after the last `:` sets the tag. Without a tag, the image has no tag.

It also accepts an object:

```yaml
repository: string # required
tag: string
```

See [Work Image](release.md#work-image) for the image convention and build steps.

## Model

`model` sets the default OpenCode model. It uses `<provider>/<model>`, for example `anthropic/claude-sonnet-5-5`. A workflow `model` overrides it. See [Model](opencode.md#model).

## Dead Letter

`deadLetter` sets where Octoba publishes a message that a workflow cannot process. The top-level value is the default for every workflow. A workflow can override it or set `deadLetter: null` to disable it. The `attempts` value sets work step attempts. Dispatch attempts come from the [cluster config](cluster-config.md#limits). See [Dead Letter](dead-letter.md).

```yaml
deadLetter: orders.failed
```

It also accepts an object:

```yaml
subject: string   # required
attempts: integer # default: 1, work only
```

## Repos

`repos` lists Git repositories that [`octoba work`](commands.md#octoba-work) clones before it runs the workflow command. Every workflow in the config file uses the same list.

```yaml
repos:
- github.com/zon/octoba
- uri: https://github.com/zon/other
  workingDir: true
```

A string is short form for `{uri: <string>}`.

`uri` is the repository host and path. A bare host and path or a `git@<host>:<path>` value uses SSH. An `https://` value uses HTTPS. Octoba rejects `http://`. See [Git Auth](git-auth.md) for the transports.

`githubInstallationId` pins the GitHub App installation for an HTTPS repo. It must hold a positive integer. Setting it on an SSH repo fails validation. Without it, the work step resolves the installation from the repository. See [Git Auth](git-auth.md#installation).

The repository goes into the work directory under its base name. The base name is the last part of the `uri` path without `.git`. For `github.com/zon/octoba`, the default `dir` is `octoba`.

`dir` overrides the directory name. It is relative to the work directory and must be one path segment. It cannot be empty, `.`, or `..`. Two repositories in one config file must not use the same directory.

`workingDir` makes the repository directory the working directory for the workflow command. It defaults to `false`. At most one repository in a config file may set it to `true`. A config file with more than one fails validation.

Each repo namespace with a config that lists `repos` must hold the `octoba-git` Secret. One Secret serves the whole namespace and holds credentials for every transport the config uses. See [Git Auth](git-auth.md#credentials) for the required keys and the Secret example.

An HTTPS repo gives the workflow command an authenticated `gh` for that installation. See [Git Auth](git-auth.md#commands).

[`octoba apply`](commands.md#octoba-apply) checks the Secret has the keys the config needs before it writes the `OctobaConfig`. When a key is missing, it requires its option: `--git-private-key`, `--git-known-hosts`, `--github-app-id`, or `--github-app-private-key`. The controller rechecks the Secret and reports a missing key in status. See [Git Auth](git-auth.md#credentials) and [Work](work.md#repositories) for how the work step uses the credentials.

## Secrets

`secrets` lists Kubernetes Secrets to mount in the work step container. The top-level list mounts on every workflow in the file. A workflow `secrets` list adds mounts for that workflow. When a workflow entry has the same `name` as a top-level entry, it replaces that entry. A list cannot name the same Secret twice.

```yaml
secrets:
- shared
- name: orders-token
  destFile: /run/secrets/orders-token
```

A string is short form for `{name: <string>}`.

An entry configures one mount:

```yaml
name: string     # required
destFile: string # mount one key at this file
destDir: string  # mount every key at this directory
```

`name` is the Secret name. The Secret must exist in the workflow namespace. [`octoba apply`](commands.md#octoba-apply) checks it before it writes the CR. The controller rechecks it.

`destFile` mounts one key as a file. The file base name names the Secret key, so `destFile: /run/secrets/token` mounts key `token`. Octoba checks the key exists.

`destDir` mounts every key in the Secret at the directory.

Set only one of `destFile` and `destDir`. Without either, the Secret mounts at `/etc/octoba/secrets/<name>`. A relative destination resolves under `/workspace`. Octoba uses an absolute destination as written. Keep destinations distinct. Do not replace the built-in mounts at `/etc/octoba/work.yaml`, `/etc/octoba/nats`, `/etc/octoba/git`, `/inputs`, `/outputs`, or `/workspace`. A destination cannot mount at or inside a configured [repo](#repos) directory, because the clone needs an empty directory. The mount is read-only.

```yaml
secrets:
- name: shared
  destDir: /etc/octoba/secrets/shared

workflows:
  orders.created:
    command: [./run.sh]
    secrets:
    - name: orders-token
      destFile: /run/secrets/orders-token
```

The controller mounts the effective list. The work ConfigMap does not hold Secret data. See [Work](work.md#step).

## Workflows

An object defining an Argo Workflow that a message triggers.

```yaml
name: string             # defaults to <repository identifier>-<subject pattern>
subjects: [string]       # additional subject patterns
image: <image>           # overrides the default image
model: string            # overrides the root model
deadLetter: <subject | <dead-letter> | null> # overrides the default
secrets: [<secret>]      # adds to or overrides the top-level mounts
ttl: string              # overrides the cluster workflow TTL
mutex: string            # serializes workflows that share this name
prompt: string           # OpenCode message. Required when command is absent
command: [string]        # workflow command. Required when prompt is absent
args: [string]           # command args. Mutually exclusive with prompt
out: [<subject> | <output>] # output subjects or objects
```

A workflow sets exactly one of `prompt` and `command`. See [Prompt](#prompt).

`name` is the workflow name. Octoba normalizes it to a DNS label. It lowercases the name, replaces non-alphanumeric characters with `-`, and trims leading and trailing `-`. An explicit name must be at most 63 characters after normalization.

The default is the normalized `<repository identifier>-<subject pattern>`. The [repository identifier](commands.md#octoba-apply) is the config's `part-of` value. When the default exceeds 63 characters, Octoba truncates the normalized name to leave room for a short hash. It appends a hash of the raw `<repository identifier>:<subject-pattern>`.

`ttl` sets how long Octoba keeps a finished Workflow. It uses a duration, for example `72h`. It defaults to `limits.workflowTTL` in the [cluster config](cluster-config.md#limits). See [Argo Workflows](argo.md#workflows).

`mutex` serializes Workflows that use the same value in the same namespace. Argo runs one of them at a time and queues the rest in creation order. It must be a DNS label and cannot use input mapping. Without it, the Workflow has no mutex.

`subjects` lists additional subject patterns that trigger the workflow. [`octoba apply`](commands.md#octoba-apply) adds the mapped subject pattern to this list and removes repeats.

A subject pattern may use `*` to match one token or `>` to match the rest.

Octoba errors if two workflows produce the same name. That includes two short defaults that collide. Set an explicit `name` on one workflow.

The controller records an activation sequence for each subject pattern when it first applies the pattern. A pattern that keeps its value keeps its sequence. A new or changed pattern starts at the next stream sequence. See [Consumers](consumers.md#start-position) for how a message matches a pattern.

### Prompt

A workflow that sets `prompt` runs `opencode run` with the prompt as the message. The prompt may use input mapping. `prompt` and `args` are mutually exclusive. See [Prompt](opencode.md#prompt).

### Input Mapping

The workflow `prompt`, `command`, `args`, and output `default` may contain input mapping, for example `{{subject}}`, `{{header.x}}`, or `{{body.order.total}}`. These values come from the NATS message. `{{body.*}}` reads the JSON body. `{{header.*}}` reads the NATS headers.

`octoba work` resolves the mapping at runtime. The `context`, `name`, `subjects`, `image`, `model`, `deadLetter`, `secrets`, and `repos` fields cannot use input mapping.

### Output

When workflows complete, they publish UTF-8 JSON messages to the NATS subjects mapped to a file path. Each output gets two names from its subject:

* Environment variable: prefix `OUTPUT_`, replace non-alphanumeric characters with `_`, and uppercase the result
* File path: replace non-alphanumeric characters with `-`, lowercase the result, then prefix `/outputs/` and append `.json`

For example, `review.created` produces `OUTPUT_REVIEW_CREATED` and `/outputs/review-created.json`.

The environment variable holds the file path. `octoba work` sets it for the workflow command. The command writes the output to that path.

Output can be an object instead of a string. The object can override the environment variable or file path and provide a default value:

```yaml
subject: string # required
env: string
file: string
default: string
```

Octoba errors if two outputs produce the same environment variable or file path. It rejects an output subject that matches any subject pattern that triggers the workflow.

`out` strings and the output object `subject`, `env`, and `file` cannot use a mapped input value. `default` may. See [Work](work.md#output) for default handling. Octoba validates all workflow output together. It errors if a single output is invalid.

## Conversion

[`octoba apply`](commands.md#octoba-apply) converts the authoring schema to the [`OctobaConfig`](octoba-config.md). It:

* Expands every shorthand to its object form
* Gives every workflow an explicit `name`
* Copies the mapped subject pattern into `subjects` and removes repeats
* Moves `namespace` to `metadata.namespace`
* Fills `openCodeSecret` when a workflow has an effective model

The controller then renders the resources and manages the consumer.
