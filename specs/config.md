# Config Specification

## Purpose

Parse and validate the `.octoba/*.yaml` repository config, resolve its defaults, and derive the repository, workflow, subject, input, and output names Octoba uses. It also defines workflow prompts and OpenCode models. See [Config Design](../docs/design/config.md) and [Commands Design](../docs/design/commands.md).

## Requirements

### Requirement: Repository Config Discovery

A command that reads repository config MUST read every file matching `.octoba/*.yaml` in the repository root as one config set. It MUST ignore files outside that pattern.

#### Scenario: Config files are discovered

- GIVEN a repository with `.octoba/orders.yaml` and `.octoba/billing.yaml`
- WHEN the command reads repository config
- THEN both files belong to the config set
- AND `.octoba/notes.txt` is ignored

#### Scenario: Config file name exceeds the label limit

- GIVEN a config file whose name without its extension is 64 characters
- WHEN the command reads repository config
- THEN it reports an error naming the file

### Requirement: Namespace Settings

Each config file MUST set `namespace`. It MUST be a namespace the [Helm chart](cluster-config.md#requirement-helm-chart-inputs) installs access for. `octobaNamespace` MUST default to `octoba` and MUST be the chart's release namespace. Every config file in a config set MUST use the same `octobaNamespace`; otherwise the command MUST report an error.

#### Scenario: Missing namespace

- GIVEN a config file without `namespace`
- WHEN the command reads repository config
- THEN it reports an error naming the file and the missing field

#### Scenario: Default Octoba namespace

- GIVEN a config file that sets `namespace` and omits `octobaNamespace`
- WHEN the command reads repository config
- THEN the config uses `octoba` as its Octoba namespace

#### Scenario: Conflicting Octoba namespaces

- GIVEN two config files with different `octobaNamespace` values
- WHEN the command reads repository config
- THEN it reports an error naming both values

### Requirement: Repository List

A config file MAY set `repos` as a list. Every workflow in the file MUST use the same list.

Each entry MUST set `uri` with a host and a path. A bare `<host>/<path>` or `git@<host>:<path>` value MUST use SSH. An `ssh://` value MUST use SSH. An `https://` value MUST use HTTPS. Octoba MUST reject `http://` and any other scheme. See [Git Auth](../docs/design/git-auth.md#transport).

Octoba SHALL derive the default `dir` from the last path segment without a trailing `.git`. An entry MAY set `dir`, which MUST be one path segment and MUST NOT be empty, `.`, or `..`. Two entries in one config file MUST NOT use the same `dir`.

An entry MAY set `workingDir`. It MUST default to `false`. At most one entry in one config file MAY set it to `true`. A second entry that sets it to `true` MUST be an error.

An entry MAY set `githubInstallationId`. It MUST hold a positive integer and MUST be set only on an HTTPS repo. Without it, the work step resolves the installation. See [Git Auth](../docs/design/git-auth.md#installation).

#### Scenario: Default repository directory

- GIVEN a repo with `uri: github.com/zon/octoba`
- WHEN the config is validated
- THEN its directory is `octoba`

#### Scenario: Directory override

- GIVEN a repo with `uri: github.com/zon/octoba` and `dir: service`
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

#### Scenario: Duplicate repository directory

- GIVEN two repos in one config file with the same `dir`
- WHEN the config is validated
- THEN the command reports an error naming both repos

#### Scenario: Several working directories

- GIVEN two repos in one config file with `workingDir: true`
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

An explicit workflow `name` MUST be at most 63 characters after normalization.

The default name MUST be the normalized `<file-name>-<subject-pattern>`, where `<file-name>` is the config file name without its extension. When the normalized default exceeds 63 characters, the command MUST truncate it to leave room for a short hash and append a hash of the raw `<file-name>:<subject-pattern>`, so the result is at most 63 characters and deterministic.

Two workflows in one apply MUST NOT produce the same name, including two truncated defaults. A collision MUST be an error.

#### Scenario: Explicit name is normalized

- GIVEN a workflow with `name: Orders_Created!`
- WHEN the config is validated
- THEN the workflow name is `orders-created`

#### Scenario: Explicit name length

- GIVEN an explicit name that normalizes to 63 characters
- WHEN the config is validated
- THEN the name is accepted
- AND a name that normalizes to 64 characters is rejected

#### Scenario: Default name

- GIVEN `orders.yaml` maps the pattern `orders.created` to a workflow
- AND the workflow has no explicit name
- WHEN the config is validated
- THEN the workflow name is `orders-orders-created`

#### Scenario: Long default name

- GIVEN a default name that exceeds 63 characters after normalization
- WHEN the config is validated
- THEN the result is at most 63 characters
- AND the result is stable across runs
- AND two different raw names produce different results

#### Scenario: Workflow name collision

- GIVEN two workflows that produce the same name
- WHEN the config is validated
- THEN the command reports an error
- AND the error tells the user to set an explicit name on one workflow

### Requirement: Workflow Definition

Each workflow MUST set exactly one of `command` or `prompt`. `command` MUST be non-empty. `prompt` MUST be non-empty. `args` is optional and MUST NOT be set with `prompt`.

An image MUST require a `repository`; `tag` is optional. A workflow `image` MUST override the top-level `image`.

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

#### Scenario: Workflow image overrides the default

- GIVEN a top-level image and a workflow image
- WHEN the config is validated
- THEN the workflow uses its own image

#### Scenario: Invalid image

- GIVEN an image object without `repository`
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Workflow TTL

- GIVEN a workflow with `ttl: 24h`
- WHEN the config is validated
- THEN the effective TTL is 24 hours
- AND a workflow without `ttl` uses `limits.workflowTTL`
- AND a value that is not a duration is rejected

### Requirement: OpenCode Models

A config file MAY set a root `model`. A workflow MAY set its own `model`. A model MUST use `<provider>/<model>`, where the provider is the part before the first `/`. The provider and model parts MUST be non-empty. A workflow model MUST override the root model.

A workflow's effective model MUST be its own model when set, otherwise the root model. The effective model SHALL set the `opencode --model` argument for a prompt workflow and SHALL signal that the workflow needs OpenCode credentials for its provider. Models MUST NOT use input mapping.

#### Scenario: Root model applies

- GIVEN a config file with `model: anthropic/claude-sonnet-5-5`
- AND a workflow without a model
- WHEN the config is validated
- THEN the workflow's effective model is `anthropic/claude-sonnet-5-5`

#### Scenario: Workflow model overrides the root model

- GIVEN a config file with a root model
- AND a workflow with its own model
- WHEN the config is validated
- THEN the workflow's effective model is its own model

#### Scenario: No model

- GIVEN a config file and a workflow without a model
- WHEN the config is validated
- THEN the workflow has no effective model

#### Scenario: Invalid model

- GIVEN a model without `/`, or with an empty provider or model part
- WHEN the config is validated
- THEN the command reports an error naming the file and field

#### Scenario: Mapping in a model

- GIVEN a root or workflow `model` that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Workflow Mutex

A workflow MAY set `mutex` to a DNS label. It MUST NOT use input mapping. Without `mutex`, the workflow MUST have no mutex.

Workflows that use the same mutex in one namespace MUST run one at a time. See [Argo Synchronization](https://argo-workflows.readthedocs.io/en/latest/synchronization/).

#### Scenario: Workflow mutex

- GIVEN a workflow with `mutex: orders-deploy`
- WHEN the config is validated
- THEN the workflow uses the mutex `orders-deploy`

#### Scenario: No mutex

- GIVEN a workflow without `mutex`
- WHEN the config is validated
- THEN the workflow has no mutex

#### Scenario: Invalid mutex

- GIVEN a workflow whose `mutex` is empty, is not a DNS label, or uses input mapping
- WHEN the config is validated
- THEN the command reports an error naming the workflow and `mutex`

### Requirement: Secret Mounts

A config file MAY set `secrets` at the top level and on a workflow. A top-level entry SHALL mount on every workflow in the file. A workflow entry SHALL add to the top-level entries. When a workflow entry and a top-level entry have the same `name`, the workflow entry SHALL replace the top-level entry. A list MUST NOT name the same Secret twice.

Each entry MUST set `name`. It MAY set `destFile` or `destDir`, but not both.

A `destFile` value MUST name a file. It SHALL mount the Secret key named by the file's base name at that path. A `destDir` value SHALL mount every key in the Secret at that directory. Without either, the Secret SHALL mount at `/etc/octoba/secrets/<name>`.

A relative destination SHALL resolve under `/workspace` and MUST NOT escape it. An absolute destination SHALL use the given path. A workflow's destinations MUST be distinct. They MUST NOT equal `/etc/octoba/work.yaml`, `/etc/octoba/nats`, `/etc/octoba/git`, `/inputs`, `/outputs`, or `/workspace`. They MUST NOT equal or fall inside a configured repo directory.

Secret mounts MUST NOT use input mapping.

A violation MUST be an error naming the file and field.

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

#### Scenario: Default destination

- GIVEN an entry named `orders-token` with no destination
- WHEN the config is validated
- THEN it mounts at `/etc/octoba/secrets/orders-token`

#### Scenario: Single key mount

- GIVEN `destFile: /run/secrets/token`
- WHEN the config is validated
- THEN the mount uses the Secret key `token`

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

The mapped subject pattern MUST be added to the workflow `subjects` list, and repeated patterns MUST be removed. Two workflows MAY share a subject pattern.

When a pattern first applies, the command MUST record an activation sequence for it. A pattern that keeps its value MUST keep its sequence. A new or changed pattern MUST start at the next stream sequence. A message MUST trigger a workflow only when its subject matches a pattern and its sequence is at or after that pattern's activation sequence.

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

- GIVEN `orders.yaml` maps `orders.created` to a workflow
- AND the workflow also lists `orders.created` and `orders.shipped` in `subjects`
- WHEN the config is validated
- THEN the workflow subjects hold `orders.created` and `orders.shipped` once each

#### Scenario: Shared pattern

- GIVEN two workflows that use the same subject pattern
- WHEN a matching message arrives
- THEN both workflows are triggered

#### Scenario: Activation sequence

- GIVEN a pattern is applied when the next stream sequence is 101
- WHEN a message at sequence 100 is matched
- THEN it does not trigger the workflow
- AND a message at sequence 101 triggers it

#### Scenario: Unchanged and changed patterns

- GIVEN a pattern has activation sequence 101
- WHEN the config is re-applied without changing the pattern
- THEN the pattern keeps sequence 101
- AND when the pattern value changes, the new pattern starts at the next stream sequence

### Requirement: Input Mapping

Workflow `prompt`, `command`, `args`, and every output `default` MAY contain input mapping. A mapping MUST use one of these forms:

* `{{subject}}` reads the source subject
* `{{header.x}}` reads header `x` from the NATS headers
* `{{body.order.total}}` reads the dotted path from the JSON body

Input mapping MUST NOT appear in `name`, `subjects`, `image`, `model`, `deadLetter`, `secrets`, `repos`, an output string, or the output `subject`, `env`, or `file`. A mapping in any of those fields MUST be an error. `octoba work` resolves the mapping at runtime.

#### Scenario: Mapping in allowed fields

- GIVEN a prompt workflow whose `prompt` uses `{{body.order.total}}`
- AND a command workflow whose `command` uses `{{subject}}` and whose `args` use `{{header.tenant}}`
- AND an output default that uses `{{body.order.total}}`
- WHEN the config is validated
- THEN the config is accepted

#### Scenario: Mapping in a disallowed field

- GIVEN a workflow `name`, `subjects`, `image`, `model`, or `deadLetter`, or a `repos` or `secrets` field, that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

#### Scenario: Mapping in an output identity

- GIVEN an output `subject`, `env`, or `file` that contains an input mapping
- WHEN the config is validated
- THEN the command reports an error naming the field

### Requirement: Outputs

The workflow `out` list MUST hold strings or output objects. A string is the output subject. An output object MUST set `subject` and MAY set `env`, `file`, and `default`. Each output publishes UTF-8 JSON to its subject.

Without an override, each output derives two names from its subject:

* Environment variable: prefix `OUTPUT_`, replace every non-alphanumeric character with `_`, and uppercase the result
* File path: replace every non-alphanumeric character with `-`, lowercase the result, then prefix `/outputs/` and append `.json`

An output object MAY override `env` or `file`. The environment variable holds the output file path. `default` MAY contain input mapping.

Two outputs MUST NOT produce the same environment variable or the same file path. An output subject MUST NOT match any subject pattern that triggers the same workflow. Each of these MUST be an error.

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

#### Scenario: All outputs are validated together

- GIVEN a workflow with several outputs where one output is invalid
- WHEN the config is validated
- THEN the whole config is rejected

### Requirement: Dead Letter Defaults

The top-level `deadLetter` MUST be the default for every workflow. A workflow MAY override it or set `deadLetter: null` to disable it. A string MUST be short form for `{subject: <string>}`.

A dead-letter object MUST set `subject`. `attempts` MUST default to 1, MUST be 1 or more, and applies only to work attempts. The dead-letter subject MUST be a literal subject and MUST NOT use input mapping.

A workflow's dead-letter subject MUST NOT match one of its own subject patterns. That MUST be an error.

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

### Requirement: Validation Errors

A config error MUST name the config file and the invalid field. A command MUST NOT apply any part of a config set that fails validation.

#### Scenario: Error names the file and field

- GIVEN an invalid workflow in `.octoba/orders.yaml`
- WHEN the config is validated
- THEN the error names `.octoba/orders.yaml` and the invalid field
