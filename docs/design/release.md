# Release Design

How Octoba builds, installs, and upgrades a release.

## Image

Octoba ships one public container image at `ghcr.io/zon/octoba`. It holds the `octoba` binary at `/usr/local/bin/octoba` and on `PATH`. It includes CA certificates. The first release supports linux/amd64 only.

The controller and webhook gateway run the image directly. See [Commands](commands.md).

The image uses a multi-stage build and a minimal base. See [Container Standard](../zpecs/containers.md).

### Work Image

A work image includes `octoba`, `git`, and `gh`. A workflow that runs `opencode` needs an image that also includes `opencode` on `PATH`. Octoba renders the OpenCode config and mounts it in the work step. See [OpenCode](opencode.md). Copy the binary from the release image in a build stage:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

Install `git` and the [gh](https://cli.github.com/) CLI with the image's package manager. The work step uses `gh` for HTTPS Git auth and gives the workflow command an installation token for `gh`. See [Git Auth](git-auth.md#https) and [Git Auth Commands](git-auth.md#commands).

A work image that runs `opencode` installs it with the OpenCode installer and pins the version.

A work image should use a binary from the same major version as the cluster. It keeps its own base and tools. Octoba does not check the image for the binary or tools. A workflow without them fails when it uses them. See [Work](work.md#step).

## Chart

The release publishes the `octoba` Helm chart as an OCI artifact at `ghcr.io/zon/charts/octoba`. The chart version is the release version without the `v`. The chart and the image share the version, so the controller and webhook gateway stay on the same build. The chart installs the `OctobaConfig` CRD. See [Helm](helm.md).

## Branches

* `dev` — integration branch. An hourly build publishes a dev release when the tip has no dev tag.
* `main` — production branch. A push publishes a prod release.

## Version

A prod release is a Git tag `v<major>.<minor>.<patch>`. The image tag is the version without the `v`. The release publishes the version tag and `latest`.

A dev release is a Git tag `v<major>.<minor>.<patch>-d<d>`, where `<d>` is one more than the newest dev tag's number. The release publishes the version tag and `dev`, and a prerelease on GitHub. Each dev release creates its own tag and moves the `dev` image tag.

The pipeline finds the newest prod tag in the repository. Dev tags never set the base.

`octoba --version` prints the release version. A `go install` build reads the module version. An image build sets the version from the release version. See [Version Command](commands.md#octoba---version).

### Bump

The `bump` file at the repository root holds one word. It sets the change from the newest prod tag to `dev`, which becomes the upcoming prod release.

* `major` — increment the major version, zero minor and patch
* `minor` — increment the minor version, zero patch
* `patch` — increment the patch
* `none` — publish no release

With no prod tag, the base is `v0.0.0`.

`bump` covers the pull request that writes it and every unreleased change already on `dev`. Set the highest level the combined change needs. A smaller pull request does not lower `bump` while larger changes are still unreleased. Write and commit it before posting each pull request. See [AGENTS.md](../../AGENTS.md).

### Dev Release

A dev build runs every hour. It skips when the `dev` tip already has a dev tag. Otherwise it applies `bump` to the newest prod tag, then appends `-d<d>`, one more than the newest dev tag's number. A commit that already has a dev tag publishes nothing.

### Prod Release

A prod release applies `bump` to the newest prod tag. A push to `main` fails when the version already exists. A `none` bump publishes nothing.

`just release` fast-forwards `main` to the `dev` tip. The prod version comes from `bump`, not from the dev version at the tip.

## Tag Protection

Prod tags are write-once. A tag ruleset includes `v*` and excludes `v*-d*`. It restricts updates and deletions. It also blocks force pushes. Creations stay allowed, so the workflow needs no bypass actor.

Do not enable the repository's immutable releases setting. It locks the tag of every published release, including dev prereleases.

The ruleset lives in GitHub repository settings. Nothing in the repository configures it.

## Pipeline

The prod release workflow runs on a push to `main`. The dev release workflow runs hourly on `dev`. Both run:

* Compute the release version. See [Version](#version)
* Build the image for linux/amd64
* Run the kind suite against the built image
* Scan the image with Trivy and stop on a high or critical vulnerability
* Push the image to GHCR
* Package and push the Helm chart to GHCR
* Create the Git tag and GitHub release for the commit after the push succeeds

The release names the published image and chart. The workflow authenticates to GHCR with the repository `GITHUB_TOKEN`. It pins every action by commit SHA.

The nightly schedule runs the kind suite and publishes nothing. See [Testing](../testing.md).

## Promotion

Promote a dev release to prod by merging `dev` into `main`:

```sh
just release
```

The recipe checks out `main`, fast-forwards it to `dev`, and pushes. It refuses when:

* The working tree is dirty.
* `dev` does not contain `main`.
* `bump` on `dev` is `none`.
* The `dev` tip has no dev release.

Promotion uses the `dev` tip. The prod version comes from `bump` and the newest prod tag. With a newest prod tag of `v1.2.3`, `bump` set to `minor`, and dev releases `v1.3.0-d1` and `v1.3.0-d2`, promotion publishes prod `v1.3.0`.

## Install

Octoba needs a Kubernetes cluster with Argo Workflows, a NATS JetStream stream, and the NATS Secret. See [Cluster Config](cluster-config.md#stream).

The [Helm chart](helm.md) uses the release image for the controller and, when `webhooks.enabled` is true, the webhook gateway. The chart version and image tag come from the release version. Workflow images include the `octoba` binary from the same major version. See [Work image](#work-image).

[Install](../install.md) gives the steps. [README](../../README.md) links it.

## Upgrade

Upgrade replaces resources in place. It deletes nothing. Existing workflows keep their image, and the new controller processes messages already in the stream. The controller and webhook gateway end on the same version.

Upgrade the chart before you re-apply any repository config. The chart updates the `OctobaConfig` CRD. The CRD is alpha and may change fields. Re-run [`octoba apply`](commands.md#octoba-apply) in every repository after the upgrade to rewrite each config. See [OctobaConfig](octoba-config.md#alpha).

The repository config `workflows` map is now `triggers`. Rename it before you re-apply. A config that still uses `workflows` fails with an error naming `triggers`. Add `schedule` entries for cron-scheduled workflows. A schedule needs the Argo `CronWorkflow` CRD. Install Argo Workflows with that CRD. The controller creates and owns the CronWorkflows. See [Schedule](schedule.md).

Rebuild work images when moving to a new major version. See [Work image](#work-image).

[Upgrade](../upgrade.md) gives the steps and names any flag changes.

## Verification

The kind suite builds the image, loads it into the cluster, installs the chart, and runs the CLI. It proves install, apply, status, dispatch, work, webhooks, delete, and replay as one flow. The suite uses the built image for the controller and the webhook gateway. Its work image includes the binary from the built image. See [Testing](../testing.md).
