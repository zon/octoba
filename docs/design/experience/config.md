# Config Design

`.octoba/config.yaml` repository config schema. Most properties are optional. The schema is easy to write. [`octoba apply`](commands.md#octoba-apply) converts it to the rigid [`OctobaConfig`](octoba-config.md).

```yaml
context: string         # Kubernetes context for apply and delete
namespace: string       # required
octobaNamespace: string # default: octoba
image: <image>          # default image
publishImage: <image>   # image for publish Workflows
model: string           # default OpenCode model
schemas: {<name>: <jsonschema | file>} # schemas that validate input and output
deadLetter: <subject | <dead-letter>> # default for every trigger and schedule
secrets: [<secret>]     # mounts on every trigger and schedule
git: <git>              # Git identity for workflow commits, defaults to Ralph's
repos: [<repo>]
webhooks:
  <subject>: <webhook>
triggers:
  <subject-pattern>: <workflow>
schedule:
  <cron>: <workflow>
```

* `context` — Sets the Kubernetes context for [`octoba apply`](commands.md#octoba-apply) and [`octoba delete`](commands.md#octoba-delete). `--context` overrides it. Without either, the commands use the current kubeconfig context. The value stays local and is not part of the `OctobaConfig`
* `namespace` — Sets the namespace the workflows run in. It must be in the [Helm chart](helm.md)'s `repoNamespaces`
* `octobaNamespace` — Where to find the cluster-wide Octoba namespace. The controller lives here. It is the chart release namespace. Defaults to `octoba`
* `<image>` — Defines the default container [image](#image) for each workflow
* `publishImage` — Sets the container [image](#image) that [`octoba publish`](commands.md#octoba-publish-subject-file) Workflows use. It defaults to the plain `ghcr.io/zon/octoba` image matching the CLI version. See [Publish Image](#publish-image)
* `model` — Sets the default OpenCode model for every workflow. See [Model](#model)
* `schemas` — Maps a name to a JSON Schema document. Workflow input and output may name one. See [Schema](#schemas)
* `deadLetter` — Default settings for a workflow that fails. See [Dead Letter](#dead-letter)
* `secrets` — Mounts Secrets on every workflow. A workflow can add or override a mount. See [Secrets](#secrets)
* `git` — Sets the Git author and committer identity for workflows. It defaults to Ralph's bot identity. See [Git](#git)
* `<repo>` — Lists Git repositories the work step clones before it runs the workflow command. See [Repos](#repos)
* `<webhooks>` — Maps a target NATS subject to a [webhook](#webhooks)
* `<triggers>` — Maps a NATS subject pattern to a [trigger](#triggers)
* `<schedule>` — Maps a cron expression to a [schedule](#schedule)

A config sets at least one trigger, schedule, or webhook.

Each repository has one config file. The [repository identifier](commands.md#octoba-apply) names the `OctobaConfig` and prefixes the default workflow names.

## Shorthands

The config schema accepts a string where an object is also valid.

* `<image>` — `repository:tag`, or an [image](#image) object. `publishImage` uses the same forms
* `<subject>` — A dead-letter subject, or a [dead-letter](#dead-letter) object
* `<secret>` — A Secret name, or a [secret](#secrets) object
* `<repo>` — A repository URI, or a [repo](#repos) object
* Schema — A file path, or a [schema](#schemas) document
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

## Publish Image

`publishImage` sets the image for Workflows that [`octoba publish`](commands.md#octoba-publish-subject-file) posts. It uses the same string or object form as [`image`](#image). It does not affect trigger or schedule workflows.

Without `publishImage`, Octoba uses `ghcr.io/zon/octoba:<version>`, where `<version>` is the running CLI version without its leading `v`. This is the plain Octoba image, not a work image.

## Model

`model` sets the default OpenCode model. It uses `<provider>/<model>`, for example `anthropic/claude-sonnet-5-5`. A workflow `model` overrides it. See [Model](opencode.md#model).

## Schemas

`schemas` maps a name to a JSON Schema document. A trigger [input](#input) and an [output](#output) may name one. The name must exist in the map.

```yaml
schemas:
  order:
    type: object
    required: [id]
    properties:
      id: {type: string}
      total: {type: number}
  invoice: schemas/invoice.json
```

A name must be non-empty and must not contain whitespace.

An entry holds the document or a file path. The file holds the document in JSON or YAML. A relative path resolves from the repository root and must not escape it. Octoba rejects an absolute path.

A schema may be unused. See [Schema](schema.md) for the document format and runtime behavior.

## Dead Letter

`deadLetter` sets the subject where Octoba publishes a failed workflow. The top-level value is the default for every trigger and schedule. A workflow can override it or set `deadLetter: null` to disable it. The `attempts` value sets work step attempts. Dispatch attempts come from the [cluster config](cluster-config.md#limits). See [Dead Letter](dead-letter.md).

```yaml
deadLetter: orders.failed
```

It also accepts an object:

```yaml
subject: string   # required
attempts: integer # default: 1, work only
```

## Git

`git` sets the Git author and committer identity for workflow commands.

```yaml
git:
  user:
    name: string  # default: ralph-zon[bot]
    email: string # default: ralph-zon[bot]@users.noreply.github.com
```

`git.user.name` defaults to `ralph-zon[bot]`. `git.user.email` defaults to `ralph-zon[bot]@users.noreply.github.com`. Each must be non-empty when set. A workflow cannot override them.

The work step uses the identity for Git operations in the step. Commits and tags the workflow command creates use it. It overrides the work image's Git identity. See [Work](work.md#repositories).

The values cannot use input mapping.

## Repos

`repos` lists Git repositories that [`octoba work`](commands.md#octoba-work) clones before it runs the workflow command. Every trigger and schedule in the config uses the same list.

```yaml
repos:
- github.com/zon/octoba
- uri: https://github.com/zon/other
  workingDir: true
```

A string is short form for `{uri: <string>}`.

`uri` is the repository host and path. A bare host and path or a `git@<host>:<path>` value uses SSH. An `https://` value uses HTTPS. Octoba rejects `http://`. It also rejects embedded credentials, query strings, and fragments. See [Git Auth](git-auth.md) for the transports.

`githubInstallationId` pins the GitHub App installation for an HTTPS repo. It must hold a positive integer. Setting it on an SSH repo fails validation. Without it, the work step resolves the installation from the repository. See [Git Auth](git-auth.md#installation).

The repository goes into the work directory under its base name. The base name is the last part of the `uri` path without `.git`. For `github.com/zon/octoba`, the default `dir` is `octoba`.

`dir` overrides the directory name. It is relative to the work directory and must be one path segment. It cannot be empty, `.`, or `..`, and cannot have leading or trailing whitespace. Two repositories in one config must not use the same directory, ignoring case.

`branch` checks out that branch after the clone. Without it, the clone uses the default branch.

`workingDir` makes the repository directory the working directory for the workflow command. It defaults to `false`. At most one repository in a config may set it to `true`. A config that sets more than one fails validation.

Each repo namespace with a config that lists `repos` must hold the `octoba-git` Secret. One Secret serves the whole namespace and holds credentials for every transport the config uses. See [Git Auth](git-auth.md#credentials) for the required keys and the Secret example.

An HTTPS repo gives the workflow command an authenticated `gh` for that installation. See [Git Auth](git-auth.md#commands).

[`octoba apply`](commands.md#octoba-apply) checks the Secret has the keys the config needs before it writes the `OctobaConfig`. When a key is missing, it requires its option: `--git-private-key`, `--git-known-hosts`, `--github-app-id`, or `--github-app-private-key`. The controller rechecks the Secret and reports a missing key in status. See [Git Auth](git-auth.md#credentials) and [Work](work.md#repositories) for how the work step uses the credentials.

## Secrets

`secrets` lists Kubernetes Secrets to mount in the work step container. The top-level list mounts on every trigger and schedule in the file. A workflow `secrets` list adds mounts for that workflow. When a workflow entry has the same `name` as a top-level entry, it replaces that entry. A list cannot name the same Secret twice.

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

Set only one of `destFile` and `destDir`. Without either, the Secret mounts at `/etc/octoba/secrets/<name>`. A relative destination resolves under `/workspace`. Octoba uses an absolute destination as written. Keep destinations separate. Do not replace the built-in mounts at `/etc/octoba/work.yaml`, `/etc/octoba/nats`, `/etc/octoba/git`, `/inputs`, `/outputs`, or `/workspace`. A destination cannot mount at or inside a configured [repo](#repos) directory, because the clone needs an empty directory. The mount is read-only.

```yaml
secrets:
- name: shared
  destDir: /etc/octoba/secrets/shared

triggers:
  orders.created:
    command: [./run.sh]
    secrets:
    - name: orders-token
      destFile: /run/secrets/orders-token
```

The controller mounts the effective list. See [Work](work.md#step).

## Webhooks

`webhooks` maps a target NATS subject to a webhook. A webhook publishes matching GitHub events for the config's repository to that subject.

```yaml
webhooks:
  github.zon/octoba.pr-comment:
    events: [issue_comment]
    filters:
      require:
      - path: sender.login
        values: [zon]
```

The map key is an exact NATS subject. It cannot contain `*` or `>`. The controller adds the subject to the stream.

A webhook holds:

```yaml
events: [string]
filters:
  require:
  - path: string
    values: [string]
  reject:
  - path: string
    values: [string]
```

`events` lists the GitHub event names the webhook accepts. An omitted or empty list matches every event. Each event name must be a non-empty NATS subject token with no `.`, `*`, `>`, or whitespace. Octoba lowercases event names and removes repeats.

`filters` filters events by properties in the JSON body. An omitted or empty object matches every event. Each `require` entry must match and each `reject` entry must not match. A filter entry sets `path` and `values`. `path` is a dot-separated path of object keys, for example `ref`, `sender.login`, or `pull_request.base.ref`. It must not be empty or have an empty segment. A path through an array does not match. A filter reads the JSON body only. `values` is a non-empty list of non-empty strings. Comparison is exact and case-sensitive. A property matches when it is a string equal to one of the values. A missing property or a non-string property does not match.

Every webhook matches on its own. The gateway publishes one message to the subject of each webhook that matches the event and filters. A webhook with no matching event or a failed filter publishes nothing. See [Webhooks](webhooks.md#request).

## Triggers

`triggers` maps a NATS subject pattern to a workflow. A message on a matching subject starts the workflow.

```yaml
triggers:
  orders.created:
    command: [./run.sh]
```

The map key is a subject pattern. [`octoba apply`](commands.md#octoba-apply) copies it into the trigger's `subjects` list and removes repeats.

A trigger may set `subjects` with additional patterns that also start it.

A subject pattern may use `*` to match one token or `>` to match the rest.

Two triggers may share a subject pattern. Both start.

An output subject must not match a pattern that triggers the same workflow. A dead-letter subject must not match one of its own patterns. See [Output](#output) and [Dead Letter](#dead-letter).

The controller records an activation sequence for each subject pattern when it first applies the pattern. A pattern that keeps its value keeps its sequence. A new or changed pattern starts at the next stream sequence. See [Consumers](consumers.md#start-position) for how a message matches a pattern.

## Schedule

`schedule` maps a cron expression to a workflow. Argo starts the workflow on the cron.

```yaml
schedule:
  "0 9 * * 1-5":
    name: weekday-report
    prompt: Summarize yesterday's orders
```

The key uses the [Argo Workflows cron schedule](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/) syntax. Octoba uses UTC unless a `TZ=` or `CRON_TZ=` prefix sets the timezone. It must not be empty. A cron key holds one workflow.

The value is a workflow. A schedule must not set `subjects`. It has no source message, so it must not use input mapping in `prompt`, `command`, `args`, or an output `default`.

A schedule may set `deadLetter`, `out`, `ttl`, `mutex`, `secrets`, `image`, `model`, and one of `prompt` and `command`. The top-level `repos`, `secrets`, `deadLetter`, `image`, and `model` work the same way as for a trigger.

Set an explicit `name` on a schedule. The default name changes with the cron expression. See [Schedule](schedule.md) for the CronWorkflow and naming rules.

## Workflow

The value of a trigger or a schedule. It defines the container, its input, and its outputs.

```yaml
name: string             # defaults from the trigger pattern or schedule
image: <image>           # overrides the default image
model: string            # overrides the root model
deadLetter: <subject | <dead-letter> | null> # overrides the default
secrets: [<secret>]      # adds to or overrides the top-level mounts
ttl: string              # overrides the cluster workflow TTL
mutex: string | boolean  # runs workflows one at a time. true uses the workflow name
prompt: string           # OpenCode message. Required when command is absent
command: [string]        # workflow command. Required when prompt is absent
args: [string]           # command args. Mutually exclusive with prompt
input: <input>           # validates the source message, triggers only
out: [<subject> | <output>] # output subjects or objects
```

A workflow sets exactly one of `prompt` and `command`. See [Prompt](#prompt).

`name` is the workflow name. Octoba normalizes it to a DNS label. It lowercases the name, replaces non-alphanumeric characters with `-`, and trims leading and trailing `-`. An explicit name must be at most 63 characters after normalization. A schedule name must be at most 52. Argo names each run by appending a suffix to the schedule name.

The default for a trigger is the normalized `<repository identifier>-<subject pattern>`. The default for a schedule is the normalized `<repository identifier>-schedule-<cron>`. The [repository identifier](commands.md#octoba-apply) is the config's `part-of` value. When a trigger default has more than 63 characters or a schedule default has more than 52, Octoba truncates the normalized name to leave room for a short hash. It appends a hash of the raw `<repository identifier>:<subject-pattern>` for a trigger or `<repository identifier>:schedule:<cron>` for a schedule.

`ttl` sets how long Octoba keeps a finished Workflow. It uses a duration, for example `72h`. It defaults to `limits.workflowTTL` in the [cluster config](cluster-config.md#limits). See [Argo Workflows](argo.md#workflows).

`mutex` makes Workflows that use the same value in the same namespace run one at a time. Argo queues the rest in creation order. Set it to a DNS label to share that name, or `true` to use the workflow's configured name. The configured name is the explicit workflow `name` when the workflow sets it, otherwise the default workflow name without the repository identifier prefix. Set it to `false` or omit it for no mutex. A string value must be a DNS label and cannot use input mapping.

Octoba errors if two workflows produce the same name. That includes a trigger and a schedule, and colliding short defaults. Set an explicit `name` on one workflow.

### Prompt

A workflow that sets `prompt` runs `opencode run` with the prompt as the message. A trigger prompt may use input mapping. A schedule prompt cannot. `prompt` and `args` are mutually exclusive. See [Prompt](opencode.md#prompt).

### Input

A trigger may set `input` to validate its source message:

```yaml
input:
  schema: order # names a schema
```

`schema` names a [schema](#schemas). [`octoba work`](work.md#input) validates the source body before the command runs. A trigger without `input` skips the check.

A schedule has no source message. It must not set `input`.

### Input Mapping

A trigger workflow's `prompt`, `command`, `args`, and output `default` may contain input mapping, for example `{{subject}}`, `{{header.x}}`, or `{{body.order.total}}`. These values come from the NATS message. `{{body.*}}` reads the JSON body. `{{header.*}}` reads the NATS headers.

A schedule workflow cannot use input mapping. It has no source message.

`octoba work` resolves the mapping at runtime. The `context`, `name`, `subjects`, `cron`, `image`, `publishImage`, `model`, `deadLetter`, `secrets`, `git`, `repos`, and `input` fields cannot use input mapping.

### Output

When workflows complete, they publish UTF-8 JSON messages to the NATS subjects mapped to a file path. Each output gets two names from its subject:

* Environment variable: prefix `OUTPUT_`, replace non-alphanumeric characters with `_`, and uppercase the result
* File path: replace non-alphanumeric characters with `-`, lowercase the result, then prefix `/outputs/` and append `.json`

For example, `review.created` produces `OUTPUT_REVIEW_CREATED` and `/outputs/review-created.json`.

The environment variable holds the file path. `octoba work` sets it for the workflow command. The command writes the output to that path. It may also call [`octoba validate`](commands.md#octoba-validate-subject-file) to check the body or [`octoba output`](commands.md#octoba-output-subject-file) to check and write it.

Output can be an object instead of a string. The object can override the environment variable or file path, provide a default value, name a schema, and turn on fanout:

```yaml
subject: string # required
env: string
file: string
default: string
schema: string
fanout: boolean
```

`schema` names a [schema](#schemas). Octoba checks the body against it before publishing, whether the body came from the output file or `octoba output`. See [Schema](schema.md#output).

When `fanout` is true, the output body must be a JSON array. Octoba publishes one message for each item to the output subject. A schema on a fanout output must allow arrays. A conflicting schema fails validation.

Octoba errors if two outputs produce the same environment variable or file path. It rejects an output subject that matches any subject pattern that triggers the same workflow. A schedule has no trigger patterns, so that rule does not apply.

`out` strings and the output object `subject`, `env`, `file`, and `schema` cannot use a mapped input value. The output `default` may use input mapping in a trigger. A schedule cannot. See [Work](work.md#output) for default handling. Octoba validates all workflow outputs together. It errors if a single output is invalid.

## Conversion

[`octoba apply`](commands.md#octoba-apply) converts the repository config to the [`OctobaConfig`](octoba-config.md). It:

* Expands every shorthand to its object form
* Gives every trigger and schedule an explicit `name`
* Copies each `webhooks` map key into a webhook `subject`
* Copies the mapped subject pattern into the trigger `subjects` and removes repeats
* Loads each schema file, then copies `schemas`, each workflow `input`, and each output `schema` into the CR
* Moves `namespace` to `metadata.namespace`
* Fills `openCodeSecret` when any trigger or schedule has an effective model

The controller then renders the resources and manages the consumer. See [Schedule](schedule.md).
