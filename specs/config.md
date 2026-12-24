# Config Specification

## Purpose

Parse and validate the `.octoba/config.yaml` repository config, resolve its defaults, and derive the repository, webhook, trigger, schedule, workflow, prompt, OpenCode model, subject, input, output, and schema settings. It also defines schema files, workflow prompts, OpenCode models, schedule cron expressions, and the string shorthands that [`octoba apply`](repository-apply.md#requirement-apply-command) converts to [`OctobaConfig`](octoba-config.md). See [Config Design](../docs/design/experience/config.md), [Schema Design](../docs/design/experience/schema.md#named-schemas), and [Schedule Design](../docs/design/experience/schedule.md).

## Requirements

### Requirement: Repository Config Discovery

A command that reads repository config MUST read `.octoba/config.yaml` in the repository root. It MUST ignore every other file under `.octoba`.

#### Scenario: Config file is discovered

- GIVEN a repository with `.octoba/config.yaml`
- WHEN the command reads repository config
- THEN it reads the file
- AND it ignores `.octoba/notes.txt` and `.octoba/other.yaml`

#### Scenario: Missing config file

- GIVEN a repository without `.octoba/config.yaml`
- WHEN the command reads repository config
- THEN it reports an error naming the file

### Requirement: Workflow Sources

A config MUST set at least one trigger, schedule, or webhook. It MAY set any combination. It MUST reject the former `workflows` map and report that the key is now `triggers`.

#### Scenario: Trigger-only config

- GIVEN a config with a `triggers` entry and no `schedule` or `webhooks`
- WHEN the config is validated
- THEN the config is accepted

#### Scenario: Schedule-only config

- GIVEN a config with a `schedule` entry and no `triggers` or `webhooks`
- WHEN the config is validated
- THEN the config is accepted

#### Scenario: Webhook-only config

- GIVEN a config with a `webhooks` entry and no `triggers` or `schedule`
- WHEN the config is validated
- THEN the config is accepted

#### Scenario: No config source

- GIVEN a config with no `triggers`, `schedule`, or `webhooks`
- WHEN the config is validated
- THEN the command reports an error naming the config

#### Scenario: Former workflows map is rejected

- GIVEN a config that still uses `workflows`
- WHEN the config is validated
- THEN the command reports an error naming `triggers`
- AND it does not write an `OctobaConfig`

### Requirement: Namespace Settings

The config MUST set `namespace`. It MUST be a namespace in `repoNamespaces` from the [cluster config](cluster-config.md#requirement-helm-chart-inputs). `octobaNamespace` MUST default to `octoba` and MUST be the chart's release namespace. Its value MUST be used as `spec.octobaNamespace`.

#### Scenario: Missing namespace

- GIVEN a config without `namespace`
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Default Octoba namespace

- GIVEN a config that sets `namespace` and omits `octobaNamespace`
- WHEN the config is validated
- THEN the config uses `octoba` as its Octoba namespace

#### Scenario: Namespace is not in the chart

- GIVEN `repoNamespaces: [shop]` and a config with `namespace: billing`
- WHEN the config is validated
- THEN the command reports an error naming the namespace

### Requirement: Kubernetes Context

A config MAY set `context`. It MUST set the Kubernetes context for `octoba apply` and `octoba delete`. `--context` MUST override it. Without either, the commands MUST use the current kubeconfig context. The value MUST stay local and MUST NOT be part of the `OctobaConfig`.

#### Scenario: Config context is used

- GIVEN a config with `context: kind-orders`
- WHEN the user runs `octoba apply` or `octoba delete` without `--context`
- THEN the command targets the `kind-orders` context

#### Scenario: Flag overrides the config context

- GIVEN a config with `context: kind-orders`
- WHEN the user runs `octoba apply --context kind-billing`
- THEN the command targets the `kind-billing` context

#### Scenario: No context is set

- GIVEN a config without `context`
- WHEN the user runs `octoba apply` or `octoba delete` without `--context`
- THEN the command targets the current kubeconfig context

### Requirement: Image

An image MAY be a string or an object. A string MUST be `repository` or `repository:tag`. A tag after the last `:` sets the tag. Without a tag, the image has no tag. An object MUST set `repository` and MAY set `tag`.

A workflow `image` MUST override the top-level `image`.

The top-level `publishImage` MUST use the same forms. It SHALL set the image for Workflows that [`octoba publish`](publish.md) posts. It MUST NOT change a trigger or schedule workflow image. Without `publishImage`, the config MUST default to `ghcr.io/zon/octoba` tagged with the running CLI version without its leading `v`.

#### Scenario: String image

- GIVEN `image: ghcr.io/zon/octoba:1.2.3`
- WHEN the config is validated
- THEN the repository is `ghcr.io/zon/octoba`
- AND the tag is `1.2.3`

#### Scenario: Object image

- GIVEN an image object with `repository` and `tag`
- WHEN the config is validated
- THEN the image uses both values

#### Scenario: Invalid image

- GIVEN an image object without `repository`
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Workflow image overrides the default

- GIVEN a top-level image and a workflow image
- WHEN the config is validated
- THEN the workflow uses its own image

#### Scenario: Publish image defaults to the plain Octoba image

- GIVEN a config without `publishImage` and a running CLI version `v1.2.3-d42`
- WHEN the config is validated
- THEN `publishImage` is `ghcr.io/zon/octoba:1.2.3-d42`

#### Scenario: Publish image is set

- GIVEN `publishImage: ghcr.io/zon/octoba:9.9.9`
- WHEN the config is validated
- THEN `publishImage` is `ghcr.io/zon/octoba:9.9.9`
- AND the workflow image is not changed

#### Scenario: Invalid publish image

- GIVEN a `publishImage` object without `repository`
- WHEN the config is validated
- THEN the command reports an error naming `publishImage.repository`

### Requirement: Git Identity

A config MAY set `git.user.name` and `git.user.email`. `git.user.name` MUST default to `ralph-zon[bot]`. `git.user.email` MUST default to `ralph-zon[bot]@users.noreply.github.com`. Each field MUST be non-empty when set. A workflow MUST NOT override them.

The values MUST NOT use input mapping.

#### Scenario: Default Git identity

- GIVEN a config without `git`
- WHEN the config is validated
- THEN `git.user.name` is `ralph-zon[bot]`
- AND `git.user.email` is `ralph-zon[bot]@users.noreply.github.com`

#### Scenario: Explicit Git identity

- GIVEN a config with `git.user.name: octocat` and `git.user.email: octocat@example.com`
- WHEN the config is validated
- THEN `git.user.name` is `octocat`
- AND `git.user.email` is `octocat@example.com`

#### Scenario: Partial Git identity override

- GIVEN a config with `git.user.name: octocat` and no `git.user.email`
- WHEN the config is validated
- THEN `git.user.name` is `octocat`
- AND `git.user.email` is `ralph-zon[bot]@users.noreply.github.com`

#### Scenario: Empty Git identity field is rejected

- GIVEN a config with an empty or whitespace-only `git.user.name` or `git.user.email`
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Mapping in a Git identity

- GIVEN `git.user.name` or `git.user.email` that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Repository List

A config MAY set `repos` as a list. Every trigger and schedule in the file MUST use the same list. An entry MAY be a string or an object. A string MUST be short form for `{uri: <string>}`.

Each entry MUST set `uri` with a host and a path. A bare `<host>/<path>` or `git@<host>:<path>` value MUST use SSH. An `ssh://` value MUST use SSH. An `https://` value MUST use HTTPS. Octoba MUST reject `http://` and any other scheme. It MUST reject userinfo, a query string, or a fragment. See [Git Auth](../docs/design/experience/git-auth.md#transport).

Octoba SHALL derive the default `dir` from the last path segment without a trailing `.git`. An entry MAY set `dir`, which MUST be one path segment and MUST NOT be empty, `.`, or `..`. Two entries in one config MUST NOT use the same `dir`.

An entry MAY set `branch`. When set, the work step checks out that branch. Without it, the work step uses the default branch.

An entry MAY set `workingDir`. It MUST default to `false`. At most one entry MAY set it to `true`. A second entry that sets it to `true` MUST be an error.

An entry MAY set `githubInstallationId`. It MUST hold a positive integer and MUST be set only on an HTTPS repo. Without it, the work step resolves the installation. See [Git Auth](../docs/design/experience/git-auth.md#installation).

#### Scenario: String repository

- GIVEN `repos: [github.com/zon/octoba]`
- WHEN the config is validated
- THEN the repo URI is `github.com/zon/octoba`
- AND its directory is `octoba`

#### Scenario: Object repository

- GIVEN a repo object with `uri: github.com/zon/octoba` and `dir: service`
- WHEN the config is validated
- THEN its directory is `service`

#### Scenario: HTTPS repository

- GIVEN a repo with `uri: https://github.com/zon/octoba`
- WHEN the config is validated
- THEN the repo uses HTTPS
- AND its directory is `octoba`

#### Scenario: Plain HTTP repository is rejected

- GIVEN a repo with `uri: http://github.com/zon/octoba`
- WHEN the config is validated
- THEN the command reports an error naming the repo `uri`

#### Scenario: Installation ID is accepted

- GIVEN an HTTPS repo with `githubInstallationId: "7890"`
- WHEN the config is validated
- THEN the repo keeps the installation ID

#### Scenario: Invalid installation ID

- GIVEN a repo with a `githubInstallationId` that is not a positive integer
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Installation ID on an SSH repo

- GIVEN an SSH repo with `githubInstallationId: "7890"`
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Repository branch

- GIVEN a repo with `branch: dev`
- WHEN the config is validated
- THEN the repo keeps `dev` as its branch

#### Scenario: Duplicate repository directory

- GIVEN two repos with the same `dir`
- WHEN the config is validated
- THEN the command reports an error naming both repos

#### Scenario: Several working directories

- GIVEN two repos with `workingDir: true`
- WHEN the config is validated
- THEN the command reports an error naming both repos

#### Scenario: Invalid repository link

- GIVEN a repo `uri` without a host or without a path
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Invalid repository directory

- GIVEN a repo `dir` that is empty, `.`, `..`, or contains a path separator
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Repository Identity

The command MUST derive a repository identifier from the repository host and path. The value MUST come from `--repo` when set, otherwise from the Git origin.

The identifier MUST be `<normalized-path>-<hash>`, where:

* `<normalized-path>` is the lowercased repository path with every non-alphanumeric character replaced by `-` and leading or trailing `-` removed
* `<hash>` is 8 characters of a hash of the full host and path

The command MUST truncate `<normalized-path>` so the complete identifier fits 63 characters. The identifier MUST be stable for the same host and path. The full host and path MUST be retained for the `octoba.io/repo` annotation.

The identifier SHALL name the `OctobaConfig`, set its `part-of` label, and prefix the default workflow names.

#### Scenario: Identifier from the Git origin

- GIVEN a repository whose origin is `github.com/zon/octoba`
- WHEN the command derives the repository identifier
- THEN the identifier starts with `zon-octoba-`
- AND it ends with an 8 character hash
- AND it is at most 63 characters

#### Scenario: Explicit repository overrides the origin

- GIVEN a Git origin of `github.com/zon/octoba`
- WHEN the command runs with `--repo github.com/zon/other`
- THEN the identifier is derived from `github.com/zon/other`

#### Scenario: Long repository path

- GIVEN a repository path whose normalized form is longer than 63 characters
- WHEN the command derives the repository identifier
- THEN the normalized path is truncated
- AND the complete identifier is at most 63 characters
- AND the hash is still present

### Requirement: Workflow Naming

A workflow name MUST be normalized to a DNS label by lowercasing it, replacing every non-alphanumeric character with `-`, and trimming leading and trailing `-`.

An explicit trigger `name` MUST be at most 63 characters after normalization. An explicit schedule `name` MUST be at most 52 characters after normalization, so Argo can append a run suffix within the 63 character limit.

The default trigger name MUST be the normalized `<repository identifier>-<subject-pattern>`. When the normalized default exceeds 63 characters, the command MUST truncate it to leave room for a short hash and append a hash of the raw `<repository identifier>:<subject-pattern>`, so the result is at most 63 characters and deterministic.

The default schedule name MUST be the normalized `<repository identifier>-schedule-<cron>`. When the normalized default exceeds 52 characters, the command MUST truncate it to leave room for a short hash and append a hash of the raw `<repository identifier>:schedule:<cron>`, so the result is at most 52 characters and deterministic.

Triggers and schedules share one name space. Two of them in one config MUST NOT produce the same name, including two truncated defaults or a trigger and a schedule. A collision MUST be an error.

#### Scenario: Explicit trigger name is normalized

- GIVEN a trigger with `name: Orders_Created!`
- WHEN the config is validated
- THEN the workflow name is `orders-created`

#### Scenario: Explicit trigger name length

- GIVEN an explicit trigger name that normalizes to 63 characters
- WHEN the config is validated
- THEN the name is accepted
- AND a name that normalizes to 64 characters is rejected

#### Scenario: Explicit schedule name length

- GIVEN an explicit schedule name that normalizes to 52 characters
- WHEN the config is validated
- THEN the name is accepted
- AND a name that normalizes to 53 characters is rejected

#### Scenario: Default trigger name

- GIVEN a repository identifier `zon-octoba-1a2b3c4d`
- AND the pattern `orders.created`
- WHEN the config is validated
- THEN the workflow name is `zon-octoba-1a2b3c4d-orders-created`

#### Scenario: Default schedule name

- GIVEN a repository identifier `zon-octoba-1a2b3c4d`
- AND the cron key `@hourly`
- WHEN the config is validated
- THEN the workflow name is `zon-octoba-1a2b3c4d-schedule-hourly`

#### Scenario: Long trigger default name

- GIVEN a trigger default name that exceeds 63 characters after normalization
- WHEN the config is validated
- THEN the result is at most 63 characters
- AND the result is stable across runs
- AND two different raw names produce different results

#### Scenario: Long schedule default name

- GIVEN a schedule default name that exceeds 52 characters after normalization
- WHEN the config is validated
- THEN the result is at most 52 characters
- AND the result is stable across runs
- AND two different cron expressions produce different results

#### Scenario: Trigger and schedule name collision

- GIVEN a trigger and a schedule that produce the same name
- WHEN the config is validated
- THEN the command reports an error
- AND the error tells the user to set an explicit name on one workflow

#### Scenario: Trigger name collision

- GIVEN two triggers that produce the same name
- WHEN the config is validated
- THEN the command reports an error
- AND the error tells the user to set an explicit name on one workflow

### Requirement: Workflow Definition

Each trigger and schedule workflow MUST set exactly one of `command` or `prompt`. `command` MUST be non-empty. `prompt` MUST be non-empty. `args` is optional and MUST NOT be set with `prompt`.

Each trigger MUST map to a subject pattern. A trigger MAY set `subjects` with more subject patterns. The mapped pattern SHALL be added to `subjects`, and repeats SHALL be removed. See [Subject Patterns](#requirement-subject-patterns).

A trigger MAY set `input.schema` to validate its source body. `input` names a [schema](#requirement-schemas) and MUST NOT appear on a schedule. A trigger without `input` skips the check. See [Input Validation](schema.md#requirement-input-validation).

Each schedule MUST map to a cron key. See [Schedule Definition](#requirement-schedule-definition).

A workflow `ttl` MUST be a duration. The effective TTL MUST be the workflow `ttl` when set, otherwise `limits.workflowTTL` from the cluster config.

#### Scenario: Missing command and prompt

- GIVEN a workflow with neither `command` nor `prompt`
- WHEN the config is validated
- THEN the command reports an error naming the workflow and field

#### Scenario: Command and prompt are both rejected

- GIVEN a workflow with both `command` and `prompt`
- WHEN the config is validated
- THEN the command reports an error naming the workflow and field

#### Scenario: Empty prompt is rejected

- GIVEN a workflow with an empty `prompt`
- WHEN the config is validated
- THEN the command reports an error naming the workflow and `prompt`

#### Scenario: Prompt with args is rejected

- GIVEN a workflow with `prompt` and `args`
- WHEN the config is validated
- THEN the command reports an error naming the workflow and `args`

#### Scenario: Workflow TTL

- GIVEN a workflow with `ttl: 24h`
- WHEN the config is validated
- THEN the effective TTL is 24 hours
- AND a workflow without `ttl` uses `limits.workflowTTL`
- AND a value that is not a duration is rejected

### Requirement: Schedule Definition

The `schedule` map MUST map each cron key to one workflow. The key MUST use the [Argo Workflows cron schedule](https://argo-workflows.readthedocs.io/en/latest/cron-workflows/) syntax. Octoba SHALL use UTC unless a `TZ=` or `CRON_TZ=` prefix sets the timezone. The key MUST NOT be empty.

A schedule workflow MUST NOT set `subjects`. It MUST NOT set `input`. It MUST NOT use input mapping in `prompt`, `command`, `args`, or an output `default`.

A schedule workflow MAY set `deadLetter`, `out`, `ttl`, `mutex`, `secrets`, `image`, and `model`. It SHALL use the top-level `repos`.

A schedule has no source message. Its workflow command MUST NOT receive `/inputs/body.json` or `/inputs/headers.json`.

Two cron keys MAY name the same time and start separate workflows.

#### Scenario: Schedule is accepted

- GIVEN `schedule` with the key `"0 9 * * 1-5"` and a prompt workflow
- WHEN the config is validated
- THEN the schedule uses the cron expression
- AND the workflow name is explicit or derived

#### Scenario: Schedule subjects are rejected

- GIVEN a schedule workflow that sets `subjects`
- WHEN the config is validated
- THEN the command reports an error naming the schedule and `subjects`

#### Scenario: Schedule input is rejected

- GIVEN a schedule workflow that sets `input`
- WHEN the config is validated
- THEN the command reports an error naming the schedule and `input`

#### Scenario: Schedule input mapping is rejected

- GIVEN a schedule whose `command`, `args`, or output `default` contains `{{body.order}}`
- WHEN the config is validated
- THEN the command reports an error naming the schedule and field

#### Scenario: Empty cron key is rejected

- GIVEN a `schedule` entry with an empty key
- WHEN the config is validated
- THEN the command reports an error naming the cron key

#### Scenario: Invalid cron expression is rejected

- GIVEN a `schedule` key that Argo Workflows does not accept
- WHEN the config is validated
- THEN the command reports an error naming the cron key

#### Scenario: Timezone prefix sets the schedule timezone

- GIVEN a `schedule` key with a `TZ=` or `CRON_TZ=` prefix
- WHEN the controller reconciles the config
- THEN the CronWorkflow uses that timezone
- AND its schedule omits the prefix

#### Scenario: Schedule uses the top-level repos

- GIVEN a config with `repos` and a schedule
- WHEN the config is validated
- THEN the schedule uses the top-level repo list

#### Scenario: Two schedules at the same time

- GIVEN two cron keys that name the same time
- WHEN the config is validated
- THEN both schedules are accepted

### Requirement: OpenCode Models

A config MAY set a root `model`. A workflow MAY set its own `model`. A model MUST use `<provider>/<model>`, where the provider is the part before the first `/`. The provider and model parts MUST be non-empty. A workflow model MUST override the root model.

A workflow's effective model MUST be its own model when set, otherwise the root model. The effective model SHALL set the `opencode --model` argument for a prompt workflow, SHALL signal that the workflow needs OpenCode credentials for its provider, and SHALL be held in the work ConfigMap for OCR credentials. Models MUST NOT use input mapping.

#### Scenario: Root model applies

- GIVEN a config with `model: anthropic/claude-sonnet-5-5`
- AND a workflow without a model
- WHEN the config is validated
- THEN the workflow's effective model is `anthropic/claude-sonnet-5-5`

#### Scenario: Workflow model overrides the root model

- GIVEN a config with a root model
- AND a workflow with its own model
- WHEN the config is validated
- THEN the workflow's effective model is its own model

#### Scenario: No model

- GIVEN a config and a workflow without a model
- WHEN the config is validated
- THEN the workflow has no effective model

#### Scenario: Invalid model

- GIVEN a model without `/`, or with an empty provider or model part
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Mapping in a model

- GIVEN a root or workflow `model` that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Schemas

A config MAY set `schemas`, a map from a name to a JSON Schema document. A trigger input and an output MAY name a schema. See [Schema](schema.md#requirement-schema-references).

A name MUST be non-empty and MUST NOT contain whitespace.

An entry SHALL be a document object or a file path. A file SHALL hold the document in JSON or YAML. A relative path SHALL resolve from the repository root and MUST NOT escape it. An absolute path MUST be rejected.

`octoba apply` SHALL read each schema file and compile every document. A missing or unreadable file, or an invalid document, SHALL be an error naming the schema.

A schema MAY be unused. See [Schema Documents](schema.md#requirement-schema-documents).

#### Scenario: Inline schema

- GIVEN a `schemas` entry holding a JSON Schema object
- WHEN the config is validated
- THEN the config keeps the document

#### Scenario: Schema file

- GIVEN `invoice: schemas/invoice.json`
- WHEN the config is validated
- THEN Octoba reads `schemas/invoice.json` from the repository root
- AND it compiles the document

#### Scenario: YAML schema file

- GIVEN a schema file holding the document in YAML
- WHEN the config is validated
- THEN Octoba reads and compiles the document

#### Scenario: Absolute schema path

- GIVEN a schema entry with an absolute file path
- WHEN the config is validated
- THEN the command reports an error naming the schema

#### Scenario: Schema path escapes the repository

- GIVEN a schema entry `../shared/invoice.json`
- WHEN the config is validated
- THEN the command reports an error naming the schema

#### Scenario: Invalid schema name

- GIVEN a schema name that is empty or contains whitespace
- WHEN the config is validated
- THEN the command reports an error naming the schema

#### Scenario: Missing schema file

- GIVEN a schema entry that names a file that does not exist
- WHEN the config is validated
- THEN the command reports an error naming the schema and file

#### Scenario: Invalid schema document

- GIVEN a schema document that is not a JSON object or does not compile
- WHEN the config is validated
- THEN the command reports an error naming the schema

#### Scenario: Unused schema

- GIVEN a schema that no trigger input or output names
- WHEN the config is validated
- THEN the config is accepted

### Requirement: Webhooks

A config MAY set `webhooks`, a map from a target NATS subject to a webhook. Each map key MUST be an exact NATS subject and MUST NOT contain `*` or `>`. The map key SHALL become the webhook `subject`.

A webhook MAY set `events` and `filters`. An omitted or empty `events` list SHALL match every event. Each event name MUST be a non-empty NATS subject token with no `.`, `*`, `>`, or whitespace. Octoba SHALL lowercase event names and remove repeats.

`filters` MAY set `require` and `reject` lists. An omitted or empty object SHALL match every event. Each entry MUST set `path` and `values`. `path` MUST be a non-empty dot-separated path of object keys, and no segment may be empty. `values` MUST be a non-empty list of non-empty strings.

Every webhook matches on its own. The gateway publishes one message to the subject of each webhook that matches the event and filters. A webhook with no matching event or a failed filter publishes nothing. See [Webhooks](webhooks.md#requirement-payload-filters) for the filter matching rules.

#### Scenario: Webhook maps a subject to a webhook

- GIVEN a config that maps `github.zon/octoba.pr-comment` to a webhook
- WHEN the config is validated
- THEN the webhook subject is `github.zon/octoba.pr-comment`

#### Scenario: Webhook subject has a wildcard

- GIVEN a webhook subject containing `*` or `>`
- WHEN the config is validated
- THEN the command reports an error naming the subject

#### Scenario: Events are normalized

- GIVEN a webhook with events `Push` and `push`
- WHEN the config is validated
- THEN the webhook has one event, `push`

#### Scenario: Event with a dot

- GIVEN a webhook with the event `pull_request.opened`
- WHEN the config is validated
- THEN it reports an error naming the event

#### Scenario: Event with a wildcard, whitespace, or empty value

- GIVEN a webhook event holding `*`, `>`, whitespace, or an empty string
- WHEN the config is validated
- THEN it reports an error naming the event

#### Scenario: Empty event list

- GIVEN a webhook with an empty `events` list
- WHEN the config is validated
- THEN it accepts the webhook

#### Scenario: Valid filters

- GIVEN a webhook whose `filters` require `ref` in `refs/heads/main` and reject `sender.login` `dependabot[bot]`
- WHEN the config is validated
- THEN it accepts the webhook

#### Scenario: Empty filters

- GIVEN a webhook that omits `filters`, or whose `require` and `reject` lists are empty
- WHEN the config is validated
- THEN it accepts the webhook

#### Scenario: Missing or empty path

- GIVEN a filter entry without `path`, with an empty path, or with an empty path segment
- WHEN the config is validated
- THEN it reports an error naming the filter entry and `path`

#### Scenario: Missing, empty, or invalid values

- GIVEN a filter entry without `values`, with an empty list, or with an empty string
- WHEN the config is validated
- THEN it reports an error naming the filter entry and `values`

### Requirement: Workflow Mutex

A workflow MAY set `mutex` to a DNS label or a boolean. A string value MUST NOT use input mapping. When `mutex` is `true`, the workflow MUST use its configured workflow name as the mutex. The configured name is the explicit workflow `name` when set, otherwise the default workflow name without the repository identifier prefix. When `mutex` is `false` or absent, the workflow MUST have no mutex.

Workflows that use the same mutex in one namespace MUST run one at a time. See [Argo Synchronization](https://argo-workflows.readthedocs.io/en/latest/synchronization/).

#### Scenario: Workflow mutex

- GIVEN a workflow with `mutex: orders-deploy`
- WHEN the config is validated
- THEN the workflow uses the mutex `orders-deploy`

#### Scenario: Boolean mutex uses the configured workflow name

- GIVEN a workflow with `name: find-outdated-dependencies` and `mutex: true`
- WHEN the config is validated
- THEN the workflow uses the mutex `find-outdated-dependencies`

#### Scenario: Boolean mutex uses the default config name without the repository prefix

- GIVEN a trigger for `orders.created` without an explicit name and with `mutex: true`
- WHEN the config is validated
- THEN the workflow uses the mutex `orders-created`

#### Scenario: Boolean false has no mutex

- GIVEN a workflow with `mutex: false`
- WHEN the config is validated
- THEN the workflow has no mutex

#### Scenario: No mutex

- GIVEN a workflow without `mutex`
- WHEN the config is validated
- THEN the workflow has no mutex

#### Scenario: Invalid mutex

- GIVEN a workflow whose `mutex` is empty, is not a DNS label, or uses input mapping
- WHEN the config is validated
- THEN the command reports an error naming the workflow and `mutex`

### Requirement: Secret Mounts

A config MAY set `secrets` at the top level and on a trigger or schedule. An entry MAY be a string or an object. A string MUST be short form for `{name: <string>}`.

A top-level entry SHALL mount on every trigger and schedule in the file. A workflow entry SHALL add to the top-level entries. When a workflow entry and a top-level entry have the same `name`, the workflow entry SHALL replace the top-level entry. A list MUST NOT name the same Secret twice.

Each entry MUST set `name`. It MAY set `destFile` or `destDir`, but not both.

A `destFile` value MUST name a file. It SHALL mount the Secret key named by the file's base name at that path. A `destDir` value SHALL mount every key in the Secret at that directory. Without either, the Secret SHALL mount at `/etc/octoba/secrets/<name>`.

A relative destination SHALL resolve under `/workspace` and MUST NOT escape it. An absolute destination SHALL use the given path. A workflow's destinations MUST be distinct. They MUST NOT equal `/etc/octoba/work.yaml`, `/etc/octoba/nats`, `/etc/octoba/git`, `/inputs`, `/outputs`, or `/workspace`. They MUST NOT equal or fall inside a configured repo directory.

Secret mounts MUST NOT use input mapping.

A violation MUST be an error naming the field.

#### Scenario: String Secret

- GIVEN `secrets: [orders-token]`
- WHEN the config is validated
- THEN the entry name is `orders-token`
- AND it mounts at `/etc/octoba/secrets/orders-token`

#### Scenario: Top-level Secret mounts on every workflow

- GIVEN a top-level `secrets` entry
- AND two workflows without their own `secrets`
- WHEN the config is validated
- THEN both workflows mount the Secret

#### Scenario: Workflow Secret adds to the top-level mounts

- GIVEN a top-level `secrets` entry
- AND a workflow with its own `secrets` entry
- WHEN the config is validated
- THEN the workflow mounts both Secrets

#### Scenario: Workflow entry replaces a top-level entry

- GIVEN a top-level entry named `orders-token` with `destDir: /run/secrets/orders`
- AND a workflow entry named `orders-token` with `destFile: /run/secrets/token`
- WHEN the config is validated
- THEN the workflow mounts `orders-token` once at `/run/secrets/token`

#### Scenario: Duplicate Secret name

- GIVEN a list with two entries named `orders-token`
- WHEN the config is validated
- THEN the command reports an error naming the second entry

#### Scenario: Both destinations are rejected

- GIVEN an entry with `destFile` and `destDir`
- WHEN the config is validated
- THEN the command reports an error naming the entry

#### Scenario: Relative destination

- GIVEN `destDir: secrets`
- WHEN the config is validated
- THEN it mounts at `/workspace/secrets`

#### Scenario: Destination conflicts

- GIVEN two entries that resolve to the same destination, or an entry that uses a built-in destination
- WHEN the config is validated
- THEN the command reports an error naming the entry

#### Scenario: Destination inside a repository

- GIVEN a repo with `dir: service`
- AND a mount destination `/workspace/service/secrets`
- WHEN the config is validated
- THEN the command reports an error naming the mount

#### Scenario: Mapping in a Secret mount

- GIVEN a `secrets` entry whose `name` or destination contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Subject Patterns

A subject pattern MUST be a valid NATS subject pattern. `*` MUST match exactly one token. `>` MUST appear at the end of a pattern and match the rest of the subject.

The mapped subject pattern MUST be added to the trigger `subjects` list, and repeated patterns MUST be removed. Two triggers MAY share a subject pattern.

A schedule MUST NOT use subject patterns.

The command MUST reject an invalid pattern. Activation sequences belong to the [controller](octoba-config.md#requirement-activation-sequences), not the config.

#### Scenario: Single-token wildcard

- GIVEN a pattern `orders.*`
- WHEN a message with subject `orders.created` is matched
- THEN it matches
- AND a message with subject `orders.created.us` does not match
- AND a message with subject `orders` does not match

#### Scenario: Rest wildcard

- GIVEN a pattern `orders.>`
- WHEN messages with subjects `orders.created` and `orders.created.us` are matched
- THEN both match

#### Scenario: Invalid pattern

- GIVEN a pattern with an empty token or with `>` before the end
- WHEN the config is validated
- THEN the command reports an error naming the pattern

#### Scenario: Mapped pattern is added

- GIVEN a config that maps `orders.created` to a trigger
- AND the trigger also lists `orders.created` and `orders.shipped` in `subjects`
- WHEN the config is validated
- THEN the trigger subjects hold `orders.created` and `orders.shipped` once each

#### Scenario: Shared pattern

- GIVEN two triggers that use the same subject pattern
- WHEN a matching message arrives
- THEN both workflows are triggered

### Requirement: Input Mapping

A trigger workflow's `prompt`, `command`, `args`, and every output `default` MAY contain input mapping. A mapping MUST use one of these forms:

* `{{subject}}` reads the source subject
* `{{header.x}}` reads header `x` from the NATS headers
* `{{body.order.total}}` reads the dotted path from the JSON body

A schedule workflow MUST NOT contain input mapping. It has no source message.

Input mapping MUST NOT appear in `context`, `name`, `subjects`, `cron`, `image`, `publishImage`, `model`, `deadLetter`, `secrets`, `git`, `repos`, `input`, an output string, or the output `subject`, `env`, `file`, or `schema`. A mapping in any of those fields MUST be an error. `octoba work` resolves the mapping at runtime.

#### Scenario: Mapping in allowed trigger fields

- GIVEN a trigger prompt workflow whose `prompt` uses `{{body.order.total}}`
- AND a trigger command workflow whose `command` uses `{{subject}}` and whose `args` use `{{header.tenant}}`
- AND an output default that uses `{{body.order.total}}`
- WHEN the config is validated
- THEN the config is accepted

#### Scenario: Mapping in a schedule

- GIVEN a schedule whose `prompt`, `command`, `args`, or output `default` contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the schedule and field

#### Scenario: Mapping in a disallowed field

- GIVEN a `context`, workflow `name`, `subjects`, `cron`, `image`, `publishImage`, `model`, or `deadLetter`, a `git`, `repos`, `secrets`, or `input` field, or an output `schema`, that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Mapping in an output identity

- GIVEN an output `subject`, `env`, or `file` that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Outputs

The workflow `out` list MUST hold strings or output objects. A string is the output subject. An output object MUST set `subject` and MAY set `env`, `file`, `default`, `schema`, and `fanout`. Each output publishes UTF-8 JSON to its subject. A `schema` MUST name a [schema](#requirement-schemas).

When `fanout` is true, the output body MUST be a JSON array. A named schema MUST allow arrays. A schema type that conflicts with an array MUST be an error.

Without an override, each output derives two names from its subject:

* Environment variable: prefix `OUTPUT_`, replace every non-alphanumeric character with `_`, and uppercase the result
* File path: replace every non-alphanumeric character with `-`, lowercase the result, then prefix `/outputs/` and append `.json`

An output object MAY override `env` or `file`. The environment variable holds the output file path. A trigger's output `default` MAY contain input mapping. A schedule's output `default` MUST NOT. An output `schema` MUST exist in `schemas` and MUST NOT use input mapping. See [Output Validation](schema.md#requirement-output-validation).

Two outputs MUST NOT produce the same environment variable or the same file path. A trigger's output subject MUST NOT match any subject pattern that triggers the same workflow. A schedule has no subject patterns, so that rule does not apply. Each violation MUST be an error.

The command MUST validate all workflow outputs together. If any output is invalid, the whole config MUST be rejected.

#### Scenario: Derived output names

- GIVEN an output subject `review.created`
- WHEN the config is validated
- THEN its environment variable is `OUTPUT_REVIEW_CREATED`
- AND its file path is `/outputs/review-created.json`

#### Scenario: Output object overrides names

- GIVEN an output object for `review.created` with `env: REVIEW_PATH` and `file: review.json`
- WHEN the config is validated
- THEN the environment variable is `REVIEW_PATH`
- AND the file path is `review.json`

#### Scenario: Output schema

- GIVEN an output object for `review.created` with `schema: review`
- AND a schema named `review`
- WHEN the config is validated
- THEN the output accepts the schema

#### Scenario: Fanout output schema

- GIVEN a fanout output with a schema that allows arrays
- WHEN the config is validated
- THEN the output accepts the schema

#### Scenario: Fanout output conflicting schema

- GIVEN a fanout output with a schema whose type is `object`
- WHEN the config is validated
- THEN the command reports an error naming the output and schema

#### Scenario: Missing output schema name

- GIVEN an output object for `review.created` with `schema: absent`
- WHEN the config is validated
- THEN the command reports an error naming the output and schema

#### Scenario: Duplicate output environment variable

- GIVEN two outputs that derive the same environment variable
- WHEN the config is validated
- THEN the command reports an error naming both outputs

#### Scenario: Duplicate output file path

- GIVEN two outputs that derive the same file path
- WHEN the config is validated
- THEN the command reports an error naming both outputs

#### Scenario: Output matches its trigger pattern

- GIVEN a workflow triggered by `orders.*`
- AND an output subject `orders.created`
- WHEN the config is validated
- THEN the command reports an error

#### Scenario: Schedule output is accepted

- GIVEN a schedule with an output subject that would match a trigger pattern in the same config
- WHEN the config is validated
- THEN the command accepts the schedule output
- AND the trigger pattern rule still applies to the trigger

#### Scenario: All outputs are validated together

- GIVEN a workflow with several outputs where one output is invalid
- WHEN the config is validated
- THEN the whole config is rejected

### Requirement: Dead Letter Defaults

The top-level `deadLetter` MUST be the default for every trigger and schedule. A workflow MAY override it or set `deadLetter: null` to disable it. A string MUST be short form for `{subject: <string>}`.

A dead-letter object MUST set `subject`. `attempts` MUST default to 1, MUST be 1 or more, and applies only to work attempts. The dead-letter subject MUST be a literal subject and MUST NOT use input mapping.

A trigger's dead-letter subject MUST NOT match one of its own subject patterns. That MUST be an error. A schedule has no subject patterns.

#### Scenario: Top-level default applies

- GIVEN a top-level `deadLetter` and a workflow without its own `deadLetter`
- WHEN the config is validated
- THEN the workflow uses the top-level dead-letter subject and attempts

#### Scenario: Workflow override and disable

- GIVEN a top-level `deadLetter` and a workflow with its own `deadLetter`
- WHEN the config is validated
- THEN the workflow uses its own dead letter
- AND a workflow with `deadLetter: null` has no dead letter

#### Scenario: Short form

- GIVEN `deadLetter: orders.failed`
- WHEN the config is validated
- THEN the subject is `orders.failed`
- AND `attempts` is 1

#### Scenario: Invalid attempts

- GIVEN a dead letter with `attempts: 0`
- WHEN the config is validated
- THEN the command reports an error

#### Scenario: Non-literal dead-letter subject

- GIVEN a dead-letter subject that contains `*` or `>`
- WHEN the config is validated
- THEN the command reports an error

#### Scenario: Mapping in a dead-letter subject

- GIVEN a dead-letter subject that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error

#### Scenario: Dead letter matches its own trigger

- GIVEN a workflow triggered by `orders.*`
- AND a dead-letter subject `orders.failed`
- WHEN the config is validated
- THEN the command reports an error

#### Scenario: Schedule dead letter is accepted

- GIVEN a schedule whose dead-letter subject matches a trigger pattern in the same config
- WHEN the config is validated
- THEN the command accepts the schedule dead letter

### Requirement: Validation Errors

A config error MUST name `.octoba/config.yaml` and the invalid field. A command MUST NOT write an `OctobaConfig` that fails validation.

The command MUST validate every schema name, schema file, and schema document with the rest of the config. It MUST reject a schema file outside the repository, an unreadable file, an uncompilable document, and an input or output that names a missing schema.

#### Scenario: Error names the file and field

- GIVEN an invalid workflow in `.octoba/config.yaml`
- WHEN the config is validated
- THEN the error names `.octoba/config.yaml` and the field
- AND no `OctobaConfig` is written
