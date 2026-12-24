# Work Design

How [`octoba work`](commands.md#octoba-work) runs a work step.

## Step

The WorkflowTemplate runs a single step with one container. The container uses the image from the [repository config](config.md) and runs `octoba work`. The work image includes `octoba`, `git`, and `gh`. The container mounts the work ConfigMap at `/etc/octoba/work.yaml`, the `octoba-nats` Secret, and the [configured Secrets](config.md#secrets) at their destinations. It also mounts emptyDirs at `/inputs`, `/outputs`, and `/workspace`. When the config lists `repos`, it also mounts the `octoba-git` Secret at `/etc/octoba/git`. When any trigger or schedule has an effective model, it mounts the rendered OpenCode Secret key at `/etc/opencode/opencode.json`. See [OpenCode](opencode.md), [OCR](ocr.md), and [Release](release.md#work-image) for the work image.

The [controller](controller.md) renders the work ConfigMap from the [repository config](config.md). The work ConfigMap holds the generated command, args, repo list, Git user identity, output mapping, dead-letter settings, and schedule expression. The work ConfigMap does not hold Secret data.

The step environment holds the NATS connection and limits from the [cluster config](cluster-config.md). The `octoba-nats` Secret contains the shared NATS credentials. See [Trust](cluster-config.md#trust).

Each configured Secret mounts read-only. `octoba work` does not read it. The workflow command reads the mounted files.

## Input

A trigger's Workflow passes the stream name, stream epoch, message sequence, source subject, target namespace, configured workflow name, and retry number as step arguments. The work ConfigMap holds the attempt limit. The retry number starts at 0.

`octoba work` fetches the message with JetStream `GetMsg`. It writes the body to `/inputs/body.json` and the headers to `/inputs/headers.json`. [`octoba input`](commands.md#octoba-input) prints the body to standard output. It fails the step when the stream no longer holds the message or the stream creation time differs from the epoch.

When the trigger sets `input.schema`, `octoba work` validates the source body against the named [schema](schema.md#input) before it writes `/inputs/body.json`. A bad body is an input failure. `octoba work` publishes a header-only work dead letter when the workflow has one. It exits with code 3, which Argo does not retry.

In a trigger step, `octoba work` resolves `{{subject}}`, `{{header.*}}`, and `{{body.*}}` in the workflow command, args, and output defaults. It sets each `OUTPUT_*` environment variable to its output file path. It adds its own directory to `PATH` for [`octoba input`](commands.md#octoba-input), [`octoba validate`](commands.md#octoba-validate-subject-file), and [`octoba output`](commands.md#octoba-output-subject-file).

A schedule's Workflow passes the run name, target namespace, configured workflow name, and retry number as step arguments. The work ConfigMap holds the cron expression, which marks the step as a schedule.

In a schedule step, `octoba work` connects to NATS for outputs and dead letters. It does not fetch a source message, write `/inputs` files, or resolve input mapping. See [Schedule](schedule.md#work).

## Repositories

The work ConfigMap holds the `repos` list from the [repository config](config.md#repos) and the resolved [Git user identity](config.md#git). `octoba work` uses the identity as the Git author and committer identity for the clones and the workflow command. It overrides any Git identity in the work image.

`octoba work` clones each repository into the `/workspace` work directory before it runs the command. The clone uses the configured `dir` or the repository base name. When the repo sets `branch`, the clone checks out that branch. It chooses SSH or HTTPS from the `uri`. See [Git Auth](git-auth.md).

It reads credentials from the `octoba-git` Secret at `/etc/octoba/git`. For SSH it uses the private key and optional known hosts. For HTTPS it uses the GitHub App key and the repo's optional `githubInstallationId` to mint an installation token. It resolves the installation when the field is absent. It uses `gh` as the Git credential helper. It does not print the token or write it to disk. It does not prompt.

The workflow command gets an installation token for one HTTPS repo. It uses the repo that sets `workingDir`, or the first HTTPS repo when none does. The token lets its `gh` commands authenticate. See [Git Auth](git-auth.md#commands).

A clone failure fails the step. It follows the [Failure](#failure) rules.

The command runs in `/workspace` by default. When one repository sets `workingDir: true`, the command runs in that repository directory.

## Run

`octoba work` runs the configured command as a child process. It forwards signals and waits for the command to exit. It maps a non-zero child exit to exit code 1. The dead-letter error text holds the child exit code. It does not publish output when the command fails or Argo cancels the step.

## Failure

The step fails on a clone failure, a command failure, a missing or invalid output, or an output publish failure. `octoba work` exits with 1 for these failures and with 3 when it cannot fetch the source message, the epoch differs, or the body fails the input schema. A schedule step never exits with 3. See [Dead Letter](dead-letter.md#work) for retry and dead-letter behavior. See [NATS Connection](nats-connection.md#work-step) for a NATS outage.

## Output

After the command succeeds, `octoba work` reads each output file. It uses the output default when the file is missing. It ignores an empty output. Without a default, a missing output fails the step. It validates each output as JSON, checks it fits `limits.natsPayload`, and checks it matches the output [schema](schema.md#output) when the output names one. It publishes each output to its subject and waits for the stream to store it.

When an output sets `fanout`, its body must be a JSON array. `octoba work` checks the array against the output schema and checks each item fits `limits.natsPayload`. It publishes one message for every item to the output subject and waits for the stream to store each message.

A workflow command may call [`octoba output`](commands.md#octoba-output-subject-file) to write an output file. `octoba work` publishes it after the command succeeds like any other output.

`octoba work` sets `Nats-Msg-Id` from the source message, target namespace, workflow name, and output subject. A retry within the stream duplicate window does not publish a second message for the same output. The stream keeps the first message for each source message, target namespace, workflow, and output subject. A fanout output also includes the item index, so each item gets its own id.

In a schedule step, `octoba work` sets `Nats-Msg-Id` from the run name, target namespace, workflow name, and output subject. A retry within one run does not publish a second output. A later run publishes again.

A publish failure fails the step. Argo may retry the step, which runs the command again. Treat workflow commands as at-least-once.
