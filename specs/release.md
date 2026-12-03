# Release Specification

## Purpose
Build, publish, install, and upgrade Octoba releases.

## Requirements

### Requirement: Release Image

Octoba SHALL publish the container image `ghcr.io/zon/octoba`. The image SHALL hold the `octoba` binary at `/usr/local/bin/octoba` and on `PATH`. It SHALL hold CA certificates.

The first release SHALL target linux/amd64 only. The image SHALL use a multi-stage build and a minimal base. See [Containers](../docs/zpecs/containers.md).

Octoba SHALL NOT check a work image for the binary. A workflow whose image lacks it SHALL fail when the container starts. See [Work](../docs/design/work.md#step).

#### Scenario: Image runs the CLI
- GIVEN the published image
- WHEN a container runs `octoba --version`
- THEN the command prints the release version

#### Scenario: Image trusts public CAs
- GIVEN the published image
- WHEN a process connects to a public TLS endpoint
- THEN the CA certificates verify the server

#### Scenario: Work image copies the binary
- GIVEN a work image that copies `/usr/local/bin/octoba` from a release image
- WHEN the workflow step runs
- THEN `octoba work` runs in the step

### Requirement: Version

A release SHALL be a Git tag `v<major>.<minor>.<patch>`. The image tag SHALL be the version without `v`. Each release SHALL publish the version tag and `latest`.

`octoba --version` SHALL print `v<major>.<minor>.<patch>` for the running build. A `go install` build SHALL read the module version. An image build SHALL set the version from the tag.

#### Scenario: Version output
- GIVEN a binary built from tag `v1.2.3`
- WHEN the user runs `octoba --version`
- THEN it prints `v1.2.3`

#### Scenario: go install version
- GIVEN the user installs `github.com/zon/octoba/cmd/octoba@v1.2.3`
- WHEN the user runs `octoba --version`
- THEN it prints `v1.2.3`

#### Scenario: Invalid tag
- GIVEN a tag that is not `v<major>.<minor>.<patch>`
- WHEN the release pipeline runs
- THEN it does not publish an image or a GitHub release

### Requirement: Release Pipeline

A push to main and a version tag SHALL build and publish the image. The pipeline SHALL:

* Build the image for linux/amd64
* Run the kind suite against the built image
* Scan the image with Trivy and stop on a high or critical vulnerability
* Push the image to GHCR

A push to main SHALL publish the `main` tag and a `sha-<commit>` tag. A version tag SHALL publish the version tag, update `latest`, and create a GitHub release after the push succeeds. The release SHALL name the published image.

The pipeline SHALL authenticate to GHCR with the repository `GITHUB_TOKEN` and pin every action by commit SHA. The nightly schedule SHALL also run the kind suite. A version tag MUST point at a commit that passed the main suite. See [Testing](../docs/testing.md).

#### Scenario: Main push publishes main tags
- GIVEN a push to main that passes the kind suite and the scan
- WHEN the pipeline completes
- THEN GHCR holds the `main` tag and the `sha-<commit>` tag

#### Scenario: Version tag publishes a release
- GIVEN a version tag `v1.2.3` on a commit that passed the main suite
- WHEN the pipeline completes
- THEN GHCR holds the `1.2.3` and `latest` tags
- AND a GitHub release names the published image

#### Scenario: High vulnerability stops the push
- GIVEN an image with a high or critical vulnerability
- WHEN the pipeline runs
- THEN it stops before pushing the image

#### Scenario: Failed kind suite stops the push
- GIVEN the kind suite fails against the built image
- WHEN the pipeline runs
- THEN it does not push the image
- AND it does not create a release

#### Scenario: Nightly suite
- GIVEN the nightly schedule
- WHEN it runs
- THEN it runs the kind suite

#### Scenario: Tag without a passing main commit
- GIVEN a version tag on a commit that did not pass the main suite
- WHEN the release pipeline runs
- THEN it does not publish the release

### Requirement: Install

Octoba SHALL document install in `docs/install.md`. `README.md` SHALL link it and the document SHALL link the rules it depends on.

Install SHALL require:

* A Kubernetes cluster with Argo Workflows
* NATS with JetStream and the stream described in [Cluster Config](cluster-config.md#requirement-nats-stream)
* The NATS Secret described in [Cluster Config](cluster-config.md#requirement-connection-settings)

Install SHALL follow these steps:

1. Install the CLI.
2. Create the Octoba namespace, the NATS Secret, and the stream.
3. Run `octoba bootstrap` with the image repository and release version.
4. Build each workflow image with the `octoba` binary.
5. Add `.octoba/*.yaml` to each repository and run `octoba apply`.
6. Run `octoba webhooks` when the cluster receives GitHub webhooks.

#### Scenario: Fresh install
- GIVEN the install prerequisites
- WHEN the user follows the install steps
- THEN bootstrap, apply, and webhooks use the release image
- AND a dispatched message creates a workflow that publishes its output

#### Scenario: Install docs cover every step
- GIVEN `docs/install.md`
- WHEN the user reads it
- THEN it lists the prerequisites and all six install steps
- AND it links the rules for each step

#### Scenario: Missing prerequisite
- GIVEN no NATS stream
- WHEN the user runs `octoba bootstrap`
- THEN it exits non-zero with an error naming the stream

### Requirement: Upgrade

Octoba SHALL document upgrade in `docs/upgrade.md`. Upgrade SHALL follow these steps:

1. Install the new CLI.
2. Run `octoba apply`. Run `octoba bootstrap` and `octoba webhooks` with the new release version.
3. Rebuild work images with the new binary when moving to a new major version.
4. Delete nothing.

The commands SHALL replace resources in place. Workflows already created SHALL keep the image they started with. The new dispatcher SHALL process messages already in the stream. The dispatcher and webhook gateway SHALL run the same version after the upgrade.

#### Scenario: Upgrade keeps existing state
- GIVEN a cluster with applied repositories
- WHEN the user follows the upgrade steps
- THEN the repositories, stream, and existing workflows remain
- AND the shared resources use the new image

#### Scenario: Existing workflow keeps its image
- GIVEN a Workflow created before the upgrade
- WHEN the upgrade completes
- THEN the Workflow keeps its original image

#### Scenario: Pending messages are processed
- GIVEN messages in the stream before the upgrade
- WHEN the new dispatcher starts
- THEN it creates Workflows for them

#### Scenario: Both services move together
- GIVEN an upgrade from one version to another
- WHEN the user follows the upgrade steps
- THEN the dispatcher and webhook gateway run the new version
- AND neither keeps the old version

### Requirement: Release Verification

The kind suite SHALL build the image, load it into the cluster, and install it with the CLI. It SHALL prove bootstrap, apply, dispatch, work, webhooks, delete, and replay as one flow. It SHALL use the built image for the dispatcher and the webhook gateway. Its work image SHALL include the binary from the built image. See [Testing](../docs/testing.md).

#### Scenario: Suite uses the built image
- GIVEN the kind suite
- WHEN it installs Octoba
- THEN the dispatcher and webhook gateway run the built image
- AND the work image holds the same binary

#### Scenario: Full flow passes
- GIVEN the kind suite
- WHEN it runs
- THEN bootstrap, apply, dispatch, work, webhooks, delete, and replay pass
