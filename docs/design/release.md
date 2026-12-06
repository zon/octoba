# Release Design

How Octoba builds, installs, and upgrades a release.

## Image

Octoba ships one public container image at `ghcr.io/zon/octoba`. It holds the `octoba` binary at `/usr/local/bin/octoba` and on `PATH`. It includes CA certificates. The first release supports linux/amd64 only.

The dispatcher and webhook gateway run the image directly. See [Commands](commands.md).

The image uses a multi-stage build and a minimal base. See [Container Standard](../zpecs/containers.md).

### Work image

By convention, a work image includes the `octoba` binary. Copy it from the release image in a build stage:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

A work image should use a binary from the same major version as the cluster. It keeps its own base and tools. Octoba does not check the image for the binary. A workflow without it fails when the container starts. See [Work](work.md#step).

## Branches

* `dev` — integration branch. A push publishes a dev release.
* `main` — production branch. A push publishes a prod release.

## Version

A prod release is a Git tag `v<major>.<minor>.<patch>`. The image tag is the version without the `v`. The release publishes the version tag and `latest`.

A dev release is a Git tag `v<major>.<minor>.<patch>-dev`. The release publishes the version tag and `dev`, and a prerelease on GitHub. Each dev release creates its own tag and moves the `dev` image tag.

The pipeline counts only tags on the branch it builds. A tag is on a branch when the branch contains its commit.

`octoba --version` prints the release version. A `go install` build reads the module version. An image build sets the version from the release version. See [Version Command](commands.md#octoba---version).

### Bump

The `bump` file at the repository root holds one word.

* `major` — increment the major version, zero minor and patch
* `minor` — increment the minor version, zero patch
* `patch` — increment the patch
* `none` — publish no release

Write `bump` before posting each pull request. See [AGENTS.md](../../AGENTS.md).

### Dev release

A dev release applies `bump` to the newest tag on `dev`, either prod or dev. With no tag, the base is `v0.0.0`. Every dev push bumps, so dev versions always advance. A commit that already has a dev tag publishes nothing.

### Prod release

A prod release uses the dev tag at the pushed `main` commit, with `-dev` removed. A push to `main` fails when the commit has no dev tag or the prod version already exists. `bump` does not apply.

Because `main` fast-forwards to the `dev` tip, a prod release may skip dev versions that were never promoted.

## Tag protection

Prod tags are write-once. A tag ruleset includes `v*` and excludes `v*-dev`. It restricts updates and deletions. It also blocks force pushes. Creations stay allowed, so the workflow needs no bypass actor.

Do not enable the repository's immutable releases setting. It locks the tag of every published release, including dev prereleases.

The ruleset lives in GitHub repository settings. Nothing in the repository configures it.

## Pipeline

A push to `dev` or `main` runs the workflow:

* Compute the release version. See [Version](#version)
* Build the image for linux/amd64
* Run the kind suite against the built image
* Scan the image with Trivy and stop on a high or critical vulnerability
* Push the image to GHCR
* Create the Git tag and GitHub release for the commit after the push succeeds

The release names the published image. The workflow authenticates to GHCR with the repository `GITHUB_TOKEN`. It pins every action by commit SHA.

The nightly schedule runs the kind suite and publishes nothing. See [Testing](../testing.md).

## Promotion

Promote a dev release to prod by merging `dev` into `main`:

```sh
just release
```

The recipe checks out `main`, fast-forwards it to `dev`, and pushes. It refuses on a dirty working tree, when `dev` does not contain `main`, when `bump` on `dev` is `none`, or when the `dev` tip has no dev release.

Promotion uses the `dev` tip, so it skips dev versions that were never promoted. Promoting after dev releases `v1.3.1-dev` and `v1.3.2-dev` publishes prod `v1.3.2`.

## Install

Octoba needs a Kubernetes cluster with Argo Workflows, a NATS JetStream stream, and the NATS Secret. See [Cluster Config](cluster-config.md#stream).

`octoba bootstrap` and `octoba webhooks` run the release image. Workflow images include the `octoba` binary from the same major version. See [Work image](#work-image).

[Install](../install.md) gives the steps. [README](../../README.md) links it.

## Upgrade

Upgrade replaces resources in place. It deletes nothing. Existing workflows keep their image, and the new dispatcher processes messages already in the stream. The dispatcher and webhook gateway end on the same version.

Rebuild work images when moving to a new major version. See [Work image](#work-image).

[Upgrade](../upgrade.md) gives the steps and names any flag changes.

## Verification

The kind suite builds the image, loads it into the cluster, and installs it with the CLI. It proves bootstrap, apply, dispatch, work, webhooks, delete, and replay as one flow. The suite uses the built image for the dispatcher and the webhook gateway. Its work image includes the binary from the built image. See [Testing](../testing.md).
