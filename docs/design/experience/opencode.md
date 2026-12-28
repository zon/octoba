# OpenCode Design

How Octoba renders and mounts the OpenCode config for a work step.

## Image

A work image that runs `opencode` includes it on `PATH`. See [Work Image](release.md#work-image).

## Model

A repository config may set a root model. A workflow may set its own model:

```yaml
model: anthropic/claude-sonnet-5-5
```

The provider is the part before the first `/`. A workflow's effective model is its own model when the workflow sets it, otherwise the root model.

The effective model does two things:

* It sets the `opencode --model` argument for a prompt workflow.
* It signals that the workflow needs OpenCode credentials for its provider.

## Credentials

[`octoba apply`](commands.md#octoba-apply) collects the provider of every effective model in the config and removes repeats. For each provider, it requires a key from one of two sources:

* `octoba apply --model-api-key <provider>=<path>`
* the existing OpenCode Secret

A `--model-api-key` entry serves every config that uses that provider.

`octoba apply` builds the OpenCode config from the provider keys. It sets each key at `providers.<provider>.settings.apiKey`.

An explicit option replaces and rotates the existing key. `octoba apply` fails before it writes the `OctobaConfig` when a provider has no key.

A credential never goes in the repository or the `OctobaConfig`. The cloned repository may hold its own OpenCode config for other settings. `octoba apply` adds the provider keys.

## Secret

[`octoba apply`](commands.md#octoba-apply) writes the provider keys as JSON and stores them under the `opencode.json` key in an `Opaque` Secret. The Secret name is `<repository identifier>-opencode`. Octoba truncates it to 63 characters like other generated names.

`octoba apply` writes the Secret when any workflow has an effective model. It carries the standard labels, `app.kubernetes.io/component: opencode`, and the repository annotation. It sets `spec.openCodeSecret` to the Secret name.

The controller rechecks the Secret exists and adopts it with an ownerReference. It mounts the Secret in the WorkflowTemplates. [`octoba delete`](commands.md#octoba-delete) removes the Secret.

## Mount

The WorkflowTemplate mounts the Secret key `opencode.json` at `/etc/opencode/opencode.json` read-only. OpenCode reads it as its system config. The mount replaces the file only, so other files under `/etc/opencode` stay.

The controller mounts the Secret only when `spec.openCodeSecret` names a Secret.

The work step also sets up OCR credentials from this config. See [OCR](ocr.md).

## Prompt

A workflow sets exactly one of `prompt` and `command`. The controller renders a `prompt` workflow as:

* command `opencode run`
* arguments `--model <model> <prompt>` when the workflow has an effective model
* arguments `<prompt>` when it has no effective model

The prompt is one argument and may use input mapping.

## Failure

[`octoba apply`](commands.md#octoba-apply) fails before it writes the `OctobaConfig` when:

* A model value lacks a `/` or has an empty provider or model.
* A workflow sets neither or both of `prompt` and `command`.
* `prompt` is empty or the workflow also sets `args`.
* A provider from an effective model has no key from either source.
* The rendered Secret is larger than the Kubernetes Secret size limit.

The [controller](controller.md) reports a missing or invalid OpenCode Secret as `Ready=False` with `MissingSecret`.
