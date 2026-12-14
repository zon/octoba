# Upgrade

How to upgrade an Octoba release. See [Release](design/release.md#upgrade) for the upgrade rules.

## Steps

### 1. Install the new CLI

```sh
go install github.com/zon/octoba/cmd/octoba@v1.2.3
octoba --version
```

Use the new release tag in place of `v1.2.3`. See [Release Version](design/release.md#version) and [Version Command](design/commands.md#octoba---version).

### 2. Upgrade the chart, then re-apply every repository config

Upgrade the [Helm chart](design/helm.md) with the new release version. It installs the new `OctobaConfig` CRD and the new controller:

```sh
helm upgrade octoba oci://ghcr.io/zon/charts/octoba \
  --version 1.2.3 \
  --namespace octoba \
  --values values.yaml
```

Then run `octoba apply` in every repository:

```sh
octoba apply
```

The CRD is alpha and may change fields. Re-running `octoba apply` rewrites each `OctobaConfig` and waits for `Ready`. See [OctobaConfig](design/octoba-config.md#alpha).

When the cluster receives GitHub webhooks and the chart has `webhooks.enabled: true`, the controller adds the webhook subjects after it reconciles the `webhooks` ConfigMap. You do not run a command.

Use the new release version without `v` as the chart version and image tag. See [Helm](design/helm.md), [Webhooks](design/webhooks.md#subjects), and [Cluster Config](design/cluster-config.md#connection).

### 3. Rebuild work images for a new major version

When moving to a new major version, rebuild each workflow image with the new binary:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

Workflows already created keep the image they started with. See [Work Image](design/release.md#work-image) and [Work](design/work.md#step).

### 4. Delete nothing

The commands replace resources in place. Keep the namespace, Secrets, stream, and repositories. The new controller processes messages already in the stream.

Keep the controller and webhook gateway on the same version after the upgrade.

The chart updates the `OctobaConfig` CRD. The CRD is alpha and may change fields. Re-run `octoba apply` in every repository after the upgrade to rewrite each config.

## Config Changes

The repository config `workflows` map is now `triggers`. Rename it before you re-apply. A config that still uses `workflows` fails with an error naming `triggers`.

Add `schedule` entries for cron workflows. See [Config Schedule](design/config.md#schedule) and [Schedule](design/schedule.md).

A schedule needs the Argo `CronWorkflow` CRD. Install Argo Workflows with that CRD before you apply a schedule. The controller creates and owns the CronWorkflows.

Add `schemas` to name JSON Schema documents. A trigger may set `input.schema` to validate its source body, and an output may set `schema` to validate its body. Each name must exist in `schemas`. See [Schema](design/schema.md), [Input](design/config.md#input), and [Output](design/config.md#output).

## Command Changes

`octoba validate <subject> [<file>]` now reads the work ConfigMap and requires `<subject>` to name one of the workflow outputs. It accepts an optional file and reads standard input when the file is absent or `-`. See [Validate](design/commands.md#octoba-validate-subject-file).

`octoba publish <subject> [<file>]` runs the same checks, then writes the output file. See [Publish](design/commands.md#octoba-publish-subject-file).

## Flag Changes

`octoba apply` no longer accepts `--image-repository`, `--image-tag`, or `--nats-url`. Set the workflow image in `.octoba/config.yaml` with the [Config Image](design/config.md#image) fields. `octoba apply` writes the `OctobaConfig` and waits for `Ready`. Octoba removes the `octoba webhooks` command. The controller adds the webhook subjects. `octoba bootstrap` no longer takes image flags or changes resources. It checks the NATS Secret and stream.
