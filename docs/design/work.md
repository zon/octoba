# Work Design

How [`octoba work`](commands.md#octoba-work) runs a workflow step.

## Step

The WorkflowTemplate runs a single step. It has an init container and one workflow container:

* The init container uses the Octoba image and copies the `octoba` binary into an emptyDir mounted at `/octoba`
* The workflow container runs `/octoba/bin/octoba work`

The workflow container uses the image from the [config](config.md). It mounts the work ConfigMap at `/etc/octoba/work.yaml` and the copied NATS Secret. It mounts emptyDirs at `/inputs` and `/outputs`. The work ConfigMap holds the generated command, args, output mapping, and dead-letter settings from the [config](config.md).

The step environment holds the NATS connection and limits from the [cluster config](cluster-config.md). The copied Secret contains the NATS credentials. The credential needs JetStream read access to the stream and publish access to the output and dead-letter subjects.

## Input

The Workflow passes the stream name, message sequence, source subject, Workflow name, and retry number as step arguments. The work ConfigMap holds the attempt limit. The retry number starts at 0. `octoba work` fetches the message with JetStream `GetMsg`. It writes the body to `/inputs/body.json` and the headers to `/inputs/headers.json`. It fails the step when the stream no longer holds the message.

`octoba work` resolves `{{subject}}`, `{{header.*}}`, and `{{body.*}}` in the workflow command, args, and output defaults. It sets each `OUTPUT_*` environment variable to its output file path. It adds the Octoba binary to `PATH` for [`octoba validate`](commands.md#octoba-validate-subject-file).

## Run

`octoba work` runs the configured command as a child process. It forwards signals and waits for the command to exit. It does not publish output when the command fails or the step is cancelled.

## Failure

`octoba work` publishes a [dead letter](dead-letter.md) on the last attempt when the step fails. This includes a command failure, a missing or invalid output, and an output publish failure. It then exits with a failure.

Earlier attempts exit without publishing. Argo retries the step, so the command may run more than once before the dead letter.

`octoba work` publishes a header-only dead letter when it cannot fetch the source message. It does not wait for more attempts.

## Output

After the command succeeds, `octoba work` reads each output file. It uses the output default when the file is missing. It ignores an empty output. It fails the step when a required output is missing. It validates each output as JSON and checks it fits `limits.natsPayload`. It publishes each output to its subject and waits for the stream to store it. It does not wait for a consumer or a Workflow.

`octoba work` sets `Nats-Msg-Id` from the Workflow name, output subject, and content hash. A retry within the stream duplicate window does not publish a second message.

A publish failure fails the step. Argo may retry the step, which runs the command again. Treat workflow commands as at-least-once.
