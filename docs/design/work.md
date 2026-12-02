# Work Design

How [`octoba work`](commands.md#octoba-work) runs a workflow step.

## Step

The WorkflowTemplate runs a single step. It has an init container and one workflow container:

* The init container uses the Octoba image and copies the `octoba` binary into an emptyDir mounted at `/octoba`
* The workflow container runs `/octoba/bin/octoba work`

The workflow container uses the image from the [repository config](config.md). It mounts the work ConfigMap at `/etc/octoba/work.yaml` and the copied NATS Secret. It mounts emptyDirs at `/inputs` and `/outputs`. The work ConfigMap holds the generated command, args, output mapping, and dead-letter settings from the [repository config](config.md).

The step environment holds the NATS connection and limits from the [cluster config](cluster-config.md). The copied Secret contains the shared NATS credentials. The credential can read every message in the stream and publish to every subject it can reach. See [Trust](cluster-config.md#trust).

## Input

The Workflow passes the stream name, stream epoch, message sequence, source subject, target namespace, configured workflow name, and retry number as step arguments. The work ConfigMap holds the work attempt limit. The retry number starts at 0. `octoba work` fetches the message with JetStream `GetMsg`. It writes the body to `/inputs/body.json` and the headers to `/inputs/headers.json`. It fails the step when the stream no longer holds the message or the stream creation time differs from the epoch.

`octoba work` resolves `{{subject}}`, `{{header.*}}`, and `{{body.*}}` in the workflow command, args, and output defaults. It sets each `OUTPUT_*` environment variable to its output file path. It adds the Octoba binary to `PATH` for [`octoba validate`](commands.md#octoba-validate-subject-file).

## Run

`octoba work` runs the configured command as a child process. It forwards signals and waits for the command to exit. It maps a non-zero child exit to exit code 1. The dead-letter error text holds the child exit code. It does not publish output when the command fails or Argo cancels the step.

## Failure

The step fails on a command failure, a missing or invalid output, or an output publish failure. `octoba work` exits with 1 for these failures. It publishes a [dead letter](dead-letter.md) on the last attempt, so the Workflow shows it.

When `octoba work` cannot fetch the source message or the epoch differs, it publishes a header-only dead letter and exits with 3. The WorkflowTemplate does not retry exit code 3.

## Output

After the command succeeds, `octoba work` reads each output file. It uses the output default when the file is missing. It ignores an empty output. It fails the step when a required output is missing. It validates each output as JSON and checks it fits `limits.natsPayload`. It publishes each output to its subject and waits for the stream to store it.

`octoba work` sets `Nats-Msg-Id` from the source stream, stream epoch, message sequence, target namespace, configured workflow name, and output subject. A retry within the stream duplicate window does not publish a second message for the same output. The stream keeps the first message for each source message, target namespace, workflow, and output subject.

A publish failure fails the step. Argo may retry the step, which runs the command again. Treat workflow commands as at-least-once.
