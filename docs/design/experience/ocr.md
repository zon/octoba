# OCR Design

How Octoba sets up OpenCodeReview credentials for a work step.

## Credentials

OCR reads its provider, model, and API keys from `$HOME/.opencodereview/config.json`. The work step mounts the OpenCode Secret at `/etc/opencode/opencode.json` when the workflow has an effective model. See [OpenCode](opencode.md).

Before it runs the workflow command, `octoba work` reads the OpenCode config and writes the OCR config. It uses the workflow's effective model for `provider` and `model`, removes any `#` variant suffix from the model, and copies each provider key from `providers.<provider>.settings.apiKey` to `providers.<provider>.api_key`.

It writes the file under `OCR_HOME` when set, otherwise `$HOME/.opencodereview`. The file is readable only by its owner.

It skips setup when the workflow has no effective model or the OpenCode config is absent. It fails the step when the model is invalid, the OpenCode config is invalid, or the provider has no API key.

## Image

A work image that runs `ocr` includes it on `PATH`. OCR uses the same model and provider keys as OpenCode. See [Work Image](release.md#work-image).
