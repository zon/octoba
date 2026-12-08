# OpenCode Design

How Octoba renders and mounts the OpenCode config for a work step.

## Image

A work image that runs `opencode` includes it on `PATH`. Octoba does not check the image for the binary. See [Work Image](release.md#work-image).

## Model

A config file may set a root model. A workflow may set its own model:

```yaml
model: anthropic/claude-sonnet-5-5
```

The provider is the part before the first `/`. The workflow model overrides the root model. A workflow's effective model is its own model when set, otherwise the root model.

The effective model does two things:

* It sets the `opencode --model` argument for a prompt workflow.
* It signals that the workflow needs OpenCode credentials for its provider.

A workflow without an effective model does not add a provider.

## Credentials

Apply collects the provider of every effective model in the config file and removes repeats. For each provider, apply requires a key from one of two sources:

* `octoba apply --model-api-key <provider>=<path>`
* the existing OpenCode Secret

A `--model-api-key` entry serves every config file that uses that provider.

Apply builds the OpenCode config from the provider keys. It sets each key at `providers.<provider>.settings.apiKey`.

An explicit option replaces the existing key, which rotates it. Apply fails before it changes any resource when a provider has no key.

A credential never goes in the repository. The cloned repository may hold its own OpenCode config for other settings. Apply adds the provider keys.

## Secret

Apply renders the provider keys to JSON and stores them under the `opencode.json` key in an `Opaque` Secret. The Secret name is `<repository identifier>-<config name>-opencode`, truncated to 63 characters like other apply names.

Apply writes the Secret when any workflow has an effective model. It carries the standard apply labels, `app.kubernetes.io/component: opencode`, and the repository annotation. It belongs to the apply resource set. Apply creates, updates, and prunes it with the config file. Apply writes it before the WorkflowTemplates that mount it. [`octoba delete`](commands.md#octoba-delete) removes it.

The Secret is the only place the keys are stored. The work ConfigMap holds no OpenCode data.

## Mount

The WorkflowTemplate mounts the Secret key `opencode.json` at `/etc/opencode/opencode.json` read-only. OpenCode reads it as its system config. The mount replaces the file only, so other files under `/etc/opencode` stay.

The template mounts the Secret only when apply writes it.

## Prompt

A workflow sets exactly one of `prompt` or `command`. Apply renders a `prompt` workflow as:

* command `opencode run`
* arguments `--model <model> <prompt>` when the workflow has an effective model
* arguments `<prompt>` when it has no effective model

The prompt is one argument. It may use input mapping. `args` cannot be set with `prompt`.

## Failure

Apply fails before it changes any resource when:

* A model value lacks a `/` or has an empty provider or model.
* A workflow sets neither or both of `prompt` and `command`.
* `prompt` is empty or set with `args`.
* A provider from an effective model has no key from either source.
* The rendered Secret exceeds the Kubernetes Secret size limit.
