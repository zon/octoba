# Release Design

How Octoba builds, installs, and upgrades a release.

## Image

Octoba ships one public container image at `ghcr.io/zon/octoba`. It holds the `octoba` binary at `/usr/local/bin/octoba` and on `PATH`. It includes CA certificates. The first release supports linux/amd64 only.

The dispatcher and webhook gateway run the image directly. See [Commands](commands.md).

By convention, a work image includes the `octoba` binary. Copy it from the release image in a build stage:

```dockerfile
COPY --from=ghcr.io/zon/octoba:1.2.3 /usr/local/bin/octoba /usr/local/bin/octoba
```

A work image should use a binary from the same major version as the cluster. It keeps its own base and tools. Octoba does not check the image for the binary. A workflow without it fails when the container starts. See [Work](work.md#step).

The image uses a multi-stage build and a minimal base. See [Container Standard](../zpecs/containers.md).

## Version

A release is a Git tag `v<major>.<minor>.<patch>`. The image tag is the version without the `v`. Each release publishes the version tag and `latest`.

Users install the CLI with Go:

```sh
go install github.com/zon/octoba/cmd/octoba@v1.2.3
```

`octoba --version` prints the release version. A `go install` build reads the module version. An image build sets the version from the tag.

## Pipeline

A push to main and a version tag both build and publish the image. The workflow:

* Build the image for linux/amd64
* Run the kind suite against the built image
* Scan the image with Trivy and stop on a high or critical vulnerability
* Push the image to GHCR

A push to main publishes the `main` tag and a `sha-<commit>` tag. A version tag publishes the version tag, updates `latest`, and creates a GitHub release for the tag after the push succeeds. The release names the published image.

The workflow authenticates to GHCR with the repository `GITHUB_TOKEN`. It pins every action by commit SHA.

The nightly schedule also runs the kind suite. A version tag must point at a commit that passed the main suite. See [Testing](../testing.md).

## Install

Prerequisites:

* A Kubernetes cluster with Argo Workflows
* NATS 2.10 or later with JetStream
* The stream described in [Cluster Config](cluster-config.md#stream)
* The NATS Secret described in [Cluster Config](cluster-config.md#secret)

Steps:

1. Install the CLI.
2. Create the Octoba namespace, the NATS Secret, and the stream.
3. Run `octoba bootstrap` with the image repository and release version.
4. Build each workflow image with the `octoba` binary.
5. Add `.octoba/*.yaml` to each repository and run `octoba apply`.
6. Run `octoba webhooks` when the cluster receives GitHub webhooks.

`docs/install.md` gives the commands and links here for the rules. [README](../../README.md) links it.

## Upgrade

1. Install the new CLI.
2. Run `octoba apply`. Run `octoba bootstrap` and `octoba webhooks` with the new release version.
3. Rebuild work images with the new binary when moving to a new major version.
4. Delete nothing. The commands replace resources in place.

Workflows already created keep the image they started with. Messages already in the stream are processed by the new dispatcher. Do not leave the dispatcher and webhook gateway on different versions after the upgrade.

`docs/upgrade.md` gives the commands and names any flag changes.

## Verification

The kind suite builds the image, loads it into the cluster, and installs it with the CLI. It proves bootstrap, apply, dispatch, work, webhooks, delete, and replay as one flow. The suite uses the built image for the dispatcher and the webhook gateway. Its work image includes the binary from the built image. See [Testing](../testing.md).
