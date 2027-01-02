# Work Specification

## Purpose

Run one workflow step from a dispatched message or a scheduled run, validate its input and output schemas, publish its outputs, and dead-letter failures. See [Work Design](../docs/design/experience/work.md), [Dead Letter Design](../docs/design/experience/dead-letter.md), [Config Specification](config.md#requirement-input-mapping), [Schema Specification](schema.md), and [Schedule Specification](schedule.md).

## Requirements

### Requirement: Work Step Inputs

`octoba work` SHALL read the work ConfigMap at `/etc/octoba/work.yaml`, the NATS connection settings and payload limit from its environment, and the NATS credentials from `/etc/octoba/nats`. It SHALL select schedule mode when the work ConfigMap holds a cron expression; otherwise it SHALL use trigger mode. The retry number SHALL start at 0 in both modes.

In trigger mode, it SHALL accept the source stream, stream epoch, message sequence, source subject, target namespace, configured workflow name, and retry number. It SHALL fetch the message with JetStream `GetMsg`. After any input schema check passes, it SHALL write the message body to `/inputs/body.json` and the headers to `/inputs/headers.json`. The headers file SHALL be a JSON object of string arrays and SHALL omit `Nats-*` headers.

When the stream does not hold the message, the fetch fails, the live stream creation time differs from the epoch, or the body fails the input schema, the command SHALL NOT run. It SHALL publish a header-only work dead letter when the workflow has one, as described in [Work Dead Letter](#requirement-work-dead-letter), and exit with code 3.

In schedule mode, it SHALL accept the run name, target namespace, configured workflow name, and retry number. It SHALL connect to NATS for outputs and dead letters. It MUST NOT fetch a source message, write `/inputs/body.json` or `/inputs/headers.json`, or resolve input mapping. A schedule step MUST NOT exit with code 3.

#### Scenario: Message inputs are written

- GIVEN a source message at sequence 42 with a JSON body and NATS headers
- WHEN `octoba work` fetches it
- THEN `/inputs/body.json` holds the message body
- AND `/inputs/headers.json` holds the headers as a JSON object of string arrays

#### Scenario: NATS headers are omitted

- GIVEN a source message with `Nats-Msg-Id` and `Content-Type` headers
- WHEN `octoba work` writes the headers file
- THEN it holds `Content-Type`
- AND it does not hold `Nats-Msg-Id`

#### Scenario: Source message is gone

- GIVEN a stream that no longer holds the source sequence
- WHEN `octoba work` starts
- THEN it does not run the command
- AND it exits with code 3

#### Scenario: Stream epoch differs

- GIVEN a recorded epoch that differs from the live stream creation time
- WHEN `octoba work` starts
- THEN it does not run the command
- AND it exits with code 3

#### Scenario: Schedule mode skips the source fetch

- GIVEN a work ConfigMap with a cron expression
- WHEN `octoba work` starts
- THEN it runs in schedule mode
- AND it does not fetch a source message
- AND it writes no input files

### Requirement: Input Schema Validation

In trigger mode, when the work ConfigMap names an input schema, `octoba work` SHALL validate the fetched source body against the schema document in the work ConfigMap after it fetches the message and before it writes `/inputs/body.json` or runs the command. It SHALL validate the body only, not the headers or the subject.

A body that does not match SHALL be an input failure. `octoba work` SHALL NOT write the input files or run the command. It SHALL publish a header-only work dead letter when the workflow has one and exit with code 3, so Argo does not retry the step.

A trigger without an input schema SHALL skip the check. A schedule MUST NOT check an input schema. See [Input Validation](schema.md#requirement-input-validation).

#### Scenario: Valid body

- GIVEN a trigger input schema that requires `id`
- AND a source body with `id`
- WHEN `octoba work` fetches the message
- THEN the schema check passes
- AND it writes `/inputs/body.json`
- AND it runs the command

#### Scenario: Invalid body

- GIVEN a trigger input schema that requires `id`
- AND a source body without `id`
- WHEN `octoba work` fetches the message
- THEN it does not write `/inputs/body.json` or `/inputs/headers.json`
- AND it does not run the command
- AND it exits with code 3

#### Scenario: Headers and subject are not checked

- GIVEN a trigger input schema
- AND source headers and a source subject that do not match the schema shape
- WHEN `octoba work` validates the body
- THEN it checks only the body

#### Scenario: No input schema

- GIVEN a trigger without an input schema
- AND any JSON source body
- WHEN `octoba work` fetches the message
- THEN it skips the schema check

#### Scenario: Schedule skips the schema check

- GIVEN a schedule
- WHEN `octoba work` runs
- THEN it does not check an input schema

### Requirement: Input Mapping

In trigger mode, `octoba work` SHALL resolve `{{subject}}`, `{{header.<name>}}`, and `{{body.<path>}}` in the workflow command, arguments, and output defaults. In schedule mode, it MUST NOT resolve input mapping.

`{{subject}}` SHALL resolve to the source subject. `{{header.<name>}}` SHALL resolve to the header value and SHALL match the header name without case sensitivity. `{{body.<path>}}` SHALL resolve to the value at the dotted path in the JSON body.

A scalar value SHALL resolve as its text. An object or array SHALL resolve as compact JSON. A missing header or body path SHALL resolve to an empty string.

#### Scenario: Command, arguments, and default are resolved

- GIVEN a command `[run, "{{body.order}}"]`, an argument `["{{header.tenant}}"]`, and a default `"{{subject}}"`
- WHEN the source body has `order: 123` and the headers have `tenant: acme`
- THEN the command argument resolves to `123`
- AND the argument resolves to `acme`
- AND the default resolves to the source subject

#### Scenario: Missing values are empty

- GIVEN a command that uses `{{header.absent}}` and `{{body.absent}}`
- WHEN the source message has no such header or body path
- THEN both mappings resolve to an empty string

#### Scenario: Schedule does not resolve mappings

- GIVEN a schedule run
- WHEN `octoba work` runs the command
- THEN it does not resolve subject, header, or body mappings

### Requirement: Repository Cloning

`octoba work` SHALL read the repo list from the work ConfigMap. Before it runs the command, it SHALL clone each repo into `/workspace/<dir>`, where `<dir>` is the repo directory. It SHALL choose the transport from the repo `uri`. See [Git Auth](../docs/design/experience/git-auth.md).

For an SSH repo, it SHALL clone `git@<host>:<path>` with the private key at `/etc/octoba/git/ssh-privatekey`. When the mounted Secret has `ssh-knownhosts`, it SHALL verify the host keys with that file. Otherwise it SHALL use the work image's known hosts.

For an HTTPS repo, it SHALL read `github-app-id` and `github-app-private-key` from `/etc/octoba/git`. It SHALL use `githubInstallationId` from the repo when set. Otherwise it SHALL resolve the installation with `GET /repos/<owner>/<repo>/installation`. It SHALL sign a JWT with the private key, exchange it for an installation token, configure `gh` as the Git credential helper for the host, and clone with the token in `GH_TOKEN`. It MUST NOT write the token to a clone URL, the work ConfigMap, or output. It SHALL use a temporary `GH_CONFIG_DIR`.

It MUST NOT prompt for credentials.

A clone, installation lookup, or token exchange failure SHALL make `octoba work` exit with code 1. It MUST NOT run the command or publish output.

When a repo sets `branch`, it SHALL clone and check out that branch. A branch that cannot be checked out SHALL be a clone failure.

The command SHALL run in `/workspace` by default. When a repo sets `workingDir: true`, the command SHALL run in that repo's directory.

#### Scenario: Repositories are cloned

- GIVEN a work ConfigMap with two repos
- WHEN `octoba work` runs
- THEN both repositories are cloned into their directories under `/workspace`
- AND the command runs after both clones finish

#### Scenario: Repository branch is checked out

- GIVEN a repo with `branch: dev`
- WHEN `octoba work` clones it
- THEN the `dev` branch is checked out

#### Scenario: Missing branch fails the clone

- GIVEN a repo with a `branch` that does not exist
- WHEN `octoba work` clones it
- THEN it exits with code 1
- AND it does not run the command

#### Scenario: Directory override

- GIVEN a repo with `dir: service`
- WHEN `octoba work` clones it
- THEN it clones into `/workspace/service`

#### Scenario: HTTPS repository is cloned

- GIVEN a work ConfigMap with an HTTPS repo and GitHub App credentials
- WHEN `octoba work` clones it
- THEN it mints an installation token
- AND it configures `gh` as the Git credential helper
- AND it does not prompt

#### Scenario: Pinned installation ID

- GIVEN an HTTPS repo with `githubInstallationId`
- WHEN `octoba work` mints the token
- THEN it uses that installation ID
- AND it does not look up the installation

#### Scenario: Installation ID is resolved

- GIVEN an HTTPS repo without `githubInstallationId`
- WHEN `octoba work` mints the token
- THEN it reads the installation for the repository

#### Scenario: Mixed transports

- GIVEN a work ConfigMap with an SSH repo and an HTTPS repo
- WHEN `octoba work` clones them
- THEN both repositories are cloned into their directories

#### Scenario: Installation lookup failure

- GIVEN an HTTPS repo whose installation cannot be read
- WHEN `octoba work` starts
- THEN it exits with code 1
- AND it does not run the command

#### Scenario: Known hosts are optional

- GIVEN an `octoba-git` Secret without `ssh-knownhosts`
- WHEN `octoba work` clones a repo
- THEN it uses the work image's known hosts
- AND it does not prompt

#### Scenario: Clone failure

- GIVEN a repo that cannot be cloned
- WHEN `octoba work` starts
- THEN it exits with code 1
- AND it does not run the command
- AND it publishes no output

#### Scenario: Default working directory

- GIVEN a config file with repos and no `workingDir: true`
- WHEN the command runs
- THEN its working directory is `/workspace`

#### Scenario: Repository working directory

- GIVEN a repo with `workingDir: true` and `dir: service`
- WHEN the command runs
- THEN its working directory is `/workspace/service`

### Requirement: Command Authentication

When the work ConfigMap lists an HTTPS repo, `octoba work` SHALL give the command an installation token so its `gh` commands and HTTPS Git operations authenticate. It SHALL use the installation of the HTTPS repo that sets `workingDir`. When no HTTPS repo sets it, it SHALL use the first HTTPS repo. Only that installation SHALL be available to the command.

For a `github.com` repo, it SHALL set `GH_TOKEN` in the command environment. For a GitHub Enterprise Server repo, it SHALL set `GH_HOST` and `GH_ENTERPRISE_TOKEN`. It MUST NOT set `GH_HOST` or `GH_ENTERPRISE_TOKEN` for `github.com`.

It SHALL configure `gh` as the Git credential helper for the host in the command environment, so the command's HTTPS Git operations authenticate.

The token MUST stay in the command environment. Octoba MUST NOT write it to a file, an argument, the work ConfigMap, or output.

When the work ConfigMap lists only SSH repos, it SHALL NOT set any of these variables. A token failure SHALL make `octoba work` exit with code 1. It MUST NOT run the command or publish output.

#### Scenario: Working directory repository is used

- GIVEN a work ConfigMap with an HTTPS repo that sets `workingDir: true`
- AND another HTTPS repo that does not
- WHEN the command runs
- THEN `GH_TOKEN` holds a token for the working directory repository's installation

#### Scenario: First HTTPS repository is used

- GIVEN a work ConfigMap with two HTTPS repos and no `workingDir: true`
- WHEN the command runs
- THEN `GH_TOKEN` holds a token for the first repository's installation

#### Scenario: GitHub Enterprise Server host

- GIVEN an HTTPS repo on a GitHub Enterprise Server host
- WHEN the command runs
- THEN `GH_HOST` holds the host
- AND `GH_ENTERPRISE_TOKEN` holds the installation token

#### Scenario: Git operations authenticate

- GIVEN a work ConfigMap with an HTTPS repo
- WHEN the command runs `git push` or `git fetch` over HTTPS
- THEN Git authenticates with the installation token
- AND the token is not in the Git configuration

#### Scenario: SSH only

- GIVEN a work ConfigMap with only SSH repos
- WHEN the command runs
- THEN it sets no GitHub token variables

#### Scenario: Token is not exposed

- GIVEN a command that receives the installation token
- WHEN `octoba work` runs it
- THEN the token is not in the command arguments
- AND it is not in the work ConfigMap
- AND it is not written to a file

#### Scenario: Token failure

- GIVEN the installation token for the command cannot be minted
- WHEN `octoba work` starts
- THEN it exits with code 1
- AND it does not run the command
- AND it publishes no output

### Requirement: Git Identity

`octoba work` SHALL read the Git user identity from the work ConfigMap. It SHALL use `git.user.name` and `git.user.email` as the Git author and committer identity for repository clones and the workflow command. The identity SHALL override any Git identity in the work image.

Commits and annotated tags the workflow command creates SHALL use the configured name and email for both author and committer.

#### Scenario: Workflow commits use the work ConfigMap identity

- GIVEN a work ConfigMap with `git.user.name` `octocat` and `git.user.email` `octocat@example.com`
- AND a work image with a different Git identity
- WHEN the command runs `git commit` and `git tag -a`
- THEN the commit author and committer name is `octocat`
- AND the commit author and committer email is `octocat@example.com`
- AND the tagger uses the same identity

#### Scenario: Default identity applies

- GIVEN a work ConfigMap with `git.user.name` `ralph-zon[bot]` and `git.user.email` `ralph-zon[bot]@users.noreply.github.com`
- WHEN the command runs `git commit`
- THEN the commit author and committer name is `ralph-zon[bot]`
- AND the commit author and committer email is `ralph-zon[bot]@users.noreply.github.com`

### Requirement: OCR Credentials

When the work ConfigMap holds a model, `octoba work` SHALL read the OpenCode config at `/etc/opencode/opencode.json` and write an OCR config before it runs the command. It SHALL set `provider` to the model provider, `model` to the model name before any `#`, and copy each non-empty key from `providers.<provider>.settings.apiKey` to `providers.<provider>.api_key`.

It SHALL write the file at `<ocr-home>/config.json`, where `<ocr-home>` is `OCR_HOME` when set, otherwise `$HOME/.opencodereview`. The file SHALL have mode 0600.

It SHALL skip setup when the work ConfigMap holds no model or the OpenCode config is absent. It SHALL fail the step with exit code 1 when the model is invalid, the OpenCode config is invalid, or the model provider has no key. It MUST NOT run the command after a setup failure.

#### Scenario: OCR config is written

- GIVEN a work ConfigMap with model `deepseek/deepseek-flash#high`
- AND an OpenCode config with a key for `deepseek`
- WHEN `octoba work` runs
- THEN it writes `provider: deepseek` and `model: deepseek-flash` in the OCR config
- AND the OCR config holds the `deepseek` API key
- AND it runs the command after writing the file

#### Scenario: OCR_HOME overrides the config directory

- GIVEN an environment with `OCR_HOME` set
- WHEN `octoba work` writes the OCR config
- THEN it writes `<OCR_HOME>/config.json`

#### Scenario: No model skips OCR setup

- GIVEN a work ConfigMap without a model
- WHEN `octoba work` runs
- THEN it writes no OCR config

#### Scenario: Missing OpenCode config skips OCR setup

- GIVEN a work ConfigMap with a model
- AND no OpenCode config at `/etc/opencode/opencode.json`
- WHEN `octoba work` runs
- THEN it writes no OCR config
- AND it runs the command

#### Scenario: Missing provider key fails setup

- GIVEN a work ConfigMap with a model
- AND an OpenCode config without a key for its provider
- WHEN `octoba work` runs
- THEN it exits with code 1
- AND it does not run the command

### Requirement: Command Execution

`octoba work` SHALL set each output's environment variable to its file path. It SHALL add the directory holding the Octoba binary to `PATH`, so the command can run `octoba validate` and `octoba output`.

It SHALL run the resolved command with its resolved arguments as a child process. It SHALL forward signals, wait for the child to exit, and pass the child's standard output and error through.

A non-zero child exit SHALL make `octoba work` exit with code 1. It MUST NOT publish any output. The failure text SHALL include the child exit code.

#### Scenario: Command runs with its environment

- GIVEN a workflow with an output `review.created`
- AND a command that writes to `$OUTPUT_REVIEW_CREATED`
- WHEN the command runs
- THEN `OUTPUT_REVIEW_CREATED` holds `/outputs/review-created.json`
- AND `octoba` is on `PATH`
- AND the command can run `octoba validate` and `octoba output`

#### Scenario: Child exit is a failure

- GIVEN a command that exits with code 7
- WHEN the command finishes
- THEN `octoba work` exits with code 1
- AND the failure text holds `7`
- AND no output is published

#### Scenario: Signals reach the child

- GIVEN a running command
- WHEN `octoba work` receives a signal
- THEN the child receives the signal

### Requirement: Output Publishing

After the command succeeds, `octoba work` SHALL read each configured output. When a file is missing, it SHALL use the output default. When there is no default, the step SHALL fail. It SHALL ignore an output that is empty after trimming whitespace.

It SHALL require each remaining output to be UTF-8 JSON, to fit `limits.natsPayload`, and to match its output schema when one is named. It SHALL validate the output file or default body only, not the headers. It SHALL publish the output to its subject and wait for the stream to store it. See [Output Validation](schema.md#requirement-output-validation).

When an output sets `fanout`, its body SHALL be a JSON array. `octoba work` SHALL validate the array against the output schema when one is named, require each item to be UTF-8 JSON that fits `limits.natsPayload`, and publish one message for each item to the output subject. It SHALL wait for the stream to store each message. Each item SHALL have a distinct `Nats-Msg-Id` from the same inputs and its array index.

In trigger mode, `Nats-Msg-Id` SHALL be deterministic from the source stream, stream epoch, message sequence, target namespace, workflow name, and output subject.

In schedule mode, `Nats-Msg-Id` SHALL be deterministic from the run name, target namespace, workflow name, and output subject.

A retry within the duplicate window MUST NOT publish a second message for the same output. An output published before a later failure SHALL remain published. See [Schedule Outputs](schedule.md#requirement-schedule-outputs).

An output read, validation, or publish failure SHALL make `octoba work` exit with code 1. See [Work Step Outage](nats-connection.md#requirement-work-step-outage) for a NATS outage.

#### Scenario: Output file is published

- GIVEN a successful command that writes `/outputs/review-created.json`
- WHEN `octoba work` publishes the output
- THEN the stream holds the file content on `review.created`
- AND `octoba work` waits for the stream to store it

#### Scenario: Missing file uses the default

- GIVEN an output with a default and no output file
- WHEN `octoba work` reads the output
- THEN it publishes the resolved default

#### Scenario: Missing file without a default

- GIVEN an output without a default and no output file
- WHEN `octoba work` reads the output
- THEN the step fails with code 1

#### Scenario: Empty output is ignored

- GIVEN an output file that holds only whitespace
- WHEN `octoba work` reads the output
- THEN it publishes nothing for that output

#### Scenario: Fanout publishes one message per item

- GIVEN a fanout output file holding a JSON array with two items
- WHEN `octoba work` publishes the output
- THEN the stream holds two messages on the output subject
- AND each message holds one array item
- AND the messages have distinct `Nats-Msg-Id` values

#### Scenario: Fanout rejects a non-array body

- GIVEN a fanout output file holding a JSON object
- WHEN `octoba work` reads the output
- THEN the step fails with code 1
- AND no message is published for that output

#### Scenario: Fanout retry does not publish twice

- GIVEN a fanout output already published for a source message
- WHEN the step runs again within the stream duplicate window
- THEN the stream holds one message for each array item

#### Scenario: Invalid output JSON

- GIVEN an output file that does not hold JSON
- WHEN `octoba work` reads the output
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Output exceeds the payload limit

- GIVEN an output larger than `limits.natsPayload`
- WHEN `octoba work` reads the output
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Output schema matches

- GIVEN an output with a schema
- AND an output file that matches it
- WHEN `octoba work` reads the output
- THEN it publishes the output

#### Scenario: Output schema mismatch

- GIVEN an output with a schema
- AND an output file that does not match it
- WHEN `octoba work` reads the output
- THEN the step fails with code 1
- AND the error names the workflow, output subject, schema, and failing path
- AND the output is not published

#### Scenario: Default matches the output schema

- GIVEN an output with a schema and a matching default
- AND no output file
- WHEN `octoba work` reads the output
- THEN it publishes the default

#### Scenario: Schedule output schema mismatch

- GIVEN a schedule output with a schema
- AND an output file that does not match it
- WHEN `octoba work` reads the output
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Retry does not publish twice

- GIVEN an output already published for a source message
- WHEN the step runs again within the stream duplicate window
- THEN the stream holds one message for that output

#### Scenario: Schedule run publishes again

- GIVEN an output already published for one schedule run
- WHEN the next run publishes the same output subject
- THEN the stream holds a message for each run

### Requirement: Work Dead Letter

The work ConfigMap SHALL hold the workflow's dead letter and attempt limit. A workflow without a dead letter SHALL run one attempt.

In trigger mode, after a work failure that follows a successful fetch and input validation, `octoba work` SHALL publish the work dead letter only on the last attempt. Every attempt SHALL exit with code 1 so Argo retries the earlier attempts. A dead-letter publish failure SHALL fail the step.

In trigger mode, the dead letter SHALL carry the envelope and `Octoba-*` headers in the [Dead Letter Design](../docs/design/experience/dead-letter.md#envelope) with phase `work`, the failed attempt starting at 1, and the failure text. The source message SHALL hold the stream, epoch, sequence, subject, headers, and JSON body. An input failure SHALL use phase `input`.

In trigger mode, `Nats-Msg-Id` SHALL be deterministic from the source stream, stream epoch, message sequence, target namespace, workflow name, and phase. An input failure and a work failure for the same source message SHALL have different `Nats-Msg-Id` values. A retry within the duplicate window MUST NOT publish a second dead letter.

In trigger mode, `octoba work` SHALL publish a header-only dead letter when it cannot fetch the source message, the epoch differs, the source body is not JSON, the source body fails the input schema, or the envelope does not fit the payload limit. The header-only failure SHALL set `Octoba-Body-Missing: true`.

In schedule mode, the dead letter SHALL omit the source message and carry the schedule and run values described in [Schedule Dead Letter](schedule.md#requirement-schedule-dead-letter).

#### Scenario: Only the last attempt dead-letters

- GIVEN a workflow with a dead letter and an attempt limit of 3
- WHEN the command fails on attempts 1, 2, and 3
- THEN attempts 1 and 2 publish no dead letter
- AND attempt 3 publishes one dead letter
- AND every attempt exits with code 1

#### Scenario: Dead letter contents

- GIVEN a failed command on attempt 3 of 3
- WHEN `octoba work` publishes the dead letter
- THEN its phase is `work`
- AND its attempt is 3
- AND its error holds the command failure
- AND its source holds the source message

#### Scenario: Fetch failure is header-only

- GIVEN a workflow with a dead letter and a source message the stream no longer holds
- WHEN `octoba work` starts
- THEN it publishes a header-only dead letter
- AND the dead letter sets `Octoba-Body-Missing: true`
- AND it exits with code 3

#### Scenario: Non-JSON body is header-only

- GIVEN a source body that is not JSON
- WHEN `octoba work` publishes the last-attempt dead letter
- THEN the dead letter has no body
- AND it sets `Octoba-Body-Missing: true`

#### Scenario: Input schema failure is header-only

- GIVEN a trigger input schema
- AND a source body that does not match it
- WHEN `octoba work` publishes the dead letter
- THEN the dead letter has no body
- AND it sets `Octoba-Body-Missing: true`
- AND its phase is `input`
- AND it exits with code 3

#### Scenario: Input and work failures have separate dead letters

- GIVEN a source message that first fails input validation
- AND the same source message later fails the command within the duplicate window
- WHEN `octoba work` publishes each dead letter
- THEN the stream holds both dead letters
- AND the input dead letter has phase `input`
- AND the work dead letter has phase `work`

#### Scenario: Oversized envelope is header-only

- GIVEN a dead-letter envelope larger than `limits.natsPayload`
- WHEN `octoba work` publishes the dead letter
- THEN the dead letter has no body
- AND it sets `Octoba-Body-Missing: true`

#### Scenario: No dead letter configured

- GIVEN a workflow without a dead letter
- WHEN the command fails
- THEN `octoba work` publishes no dead letter
- AND it exits with code 1

### Requirement: Work Exit Codes

`octoba work` SHALL exit 0 on success, 1 on a clone, command, output, config, or dead-letter failure, and 3 when it cannot fetch the source message, the epoch differs, or the body fails the input schema. It MUST NOT use code 3 for any other failure. A schedule step MUST NOT exit with code 3.

#### Scenario: Success

- GIVEN a command that succeeds and outputs that publish
- WHEN `octoba work` finishes
- THEN it exits with code 0

#### Scenario: Work failure

- GIVEN a command that fails
- WHEN `octoba work` finishes
- THEN it exits with code 1

#### Scenario: Input failure

- GIVEN a source message the stream no longer holds
- WHEN `octoba work` finishes
- THEN it exits with code 3

#### Scenario: Input schema failure

- GIVEN a source body that does not match the input schema
- WHEN `octoba work` finishes
- THEN it exits with code 3
- AND it does not run the command

#### Scenario: Schedule failure

- GIVEN a schedule command that fails
- WHEN `octoba work` finishes
- THEN it exits with code 1
- AND it does not exit with code 3
