# Release Specification

## Purpose
Build, publish, install, and upgrade Octoba releases.

## Requirements

### Requirement: Release Image

Octoba SHALL publish the container image `ghcr.io/zon/octoba`. The image SHALL hold the `octoba` binary at `/usr/local/bin/octoba` and on `PATH`. It SHALL hold CA certificates.

The first release SHALL target linux/amd64 only. The image SHALL use a multi-stage build and a minimal base. See [Containers](../docs/zpecs/containers.md).

#### Scenario: Image runs the CLI
- GIVEN the published image
- WHEN a container runs `octoba --version`
- THEN the command prints the release version

#### Scenario: Image trusts public CAs
- GIVEN the published image
- WHEN a process connects to a public TLS endpoint
- THEN the CA certificates verify the server

### Requirement: Work Image

A work image SHALL include the `octoba` binary from a release image, `git`, and the `gh` CLI on `PATH`. A work image for a workflow with an effective model SHALL also include `opencode` on `PATH`. It SHALL keep its own base and tools. Octoba SHALL NOT check the image for the binary or tools. A workflow whose image lacks them SHALL fail when it uses them. See [Work](../docs/design/experience/work.md#step), [OpenCode](../docs/design/experience/opencode.md#image), and [Git Auth](../docs/design/experience/git-auth.md#work).

#### Scenario: Work image copies the binary
- GIVEN a work image that copies `/usr/local/bin/octoba` from a release image
- WHEN the workflow step runs
- THEN `octoba work` runs in the step

#### Scenario: Work image has the clone tools
- GIVEN a work image built for Octoba
- WHEN an HTTPS clone runs
- THEN `git` and `gh` are available on `PATH`

#### Scenario: Work image has OpenCode
- GIVEN a work image for a workflow with an effective model
- WHEN the prompt command runs
- THEN `opencode` is available on `PATH`

### Requirement: Chart

Octoba SHALL publish the Helm chart as an OCI artifact at `ghcr.io/zon/charts/octoba`. The chart version MUST come from `chart/Chart.yaml` and MUST be independent of the app release version. The pipeline SHALL set the chart `appVersion` to the app release version without `v`. A prod release SHALL use the chart version as written. A dev release SHALL append `-d<d>` to the chart version using the same build number as the app dev release.

The chart SHALL install the shared resources described in [Cluster Config](cluster-config.md#requirement-shared-resources). It SHALL install the `OctobaConfig` CRD. It SHALL NOT create a namespace.

#### Scenario: Chart uses its own version
- GIVEN app release `v1.2.3` and `chart/Chart.yaml` version `0.4.0`
- WHEN the pipeline publishes the chart
- THEN the chart version is `0.4.0`
- AND the chart `appVersion` is `1.2.3`

#### Scenario: Dev chart version uses the dev build number
- GIVEN `chart/Chart.yaml` version `0.4.0` and the next dev number is 42
- WHEN the dev pipeline publishes the chart
- THEN the chart version is `0.4.0-d42`

#### Scenario: Chart installs the shared resources
- GIVEN the published chart and existing namespaces
- WHEN the user installs it
- THEN the shared resources exist
- AND the chart creates no namespace

### Requirement: Version

A prod release SHALL be a Git tag `v<major>.<minor>.<patch>`. A dev release SHALL be a Git tag `v<major>.<minor>.<patch>-d<d>`, where `<d>` is one more than the newest dev tag's number. The image tag SHALL be the version without `v`. A prod release SHALL publish the version tag and `latest`. A dev release SHALL publish the version tag and `dev`, and its GitHub release SHALL be a prerelease.

Every release SHALL read `VERSION`. See [Version File](#requirement-version-file). A dev release SHALL append `-d<d>`. Each dev release SHALL create its own tag. Dev tags SHALL NOT move.

Dev tags SHALL NOT set the version. A prod release SHALL NOT reuse a dev version.

A prod tag SHALL be immutable.

`octoba --version` SHALL print the release version for the running build. A `go install` build SHALL read the module version. An image build SHALL set the version from the computed release version.

#### Scenario: Version output
- GIVEN a binary built for release `v1.2.3`
- WHEN the user runs `octoba --version`
- THEN it prints `v1.2.3`

#### Scenario: go install version
- GIVEN the user installs `github.com/zon/octoba/cmd/octoba@v1.2.3`
- WHEN the user runs `octoba --version`
- THEN it prints `v1.2.3`

#### Scenario: Dev version output
- GIVEN an image built for dev release `v1.3.0-d42`
- WHEN a container runs `octoba --version`
- THEN it prints `v1.3.0-d42`

#### Scenario: Version file sets the base
- GIVEN `VERSION` is `1.9.0`
- WHEN the pipeline computes a version
- THEN the base is `v1.9.0`

### Requirement: Version File

The repository SHALL hold a `VERSION` file at its root. The file SHALL contain the next prod app release as `<major>.<minor>.<patch>` without `v`. The pipeline SHALL fail on any other value.

`chart/Chart.yaml` `version` SHALL hold the next prod chart release as `<major>.<minor>.<patch>`. The chart version SHALL be independent of `VERSION`. The pipeline SHALL fail when the chart version is not semver.

Each version SHALL be set relative to `main`: increment its major, minor, or patch number once to match the combined change from `main` to `dev`. It SHALL NOT increment a version already on `dev`. With no `VERSION` on `main`, the newest prod tag without `v` sets the app base. With no prod tag, the app base SHALL be `0.0.0`. With no chart version on `main`, the chart base SHALL be `0.0.0`.

`VERSION` SHALL cover the app changes in the pull request that writes it and every unreleased app change already on `dev`. The chart version SHALL cover the chart changes in the pull request and every unreleased chart change already on `dev`. A pull request SHALL bump the chart version only when the chart changes. It SHALL set the highest level each combined change needs. It SHALL keep a version when `dev` already holds it and SHALL NOT bump it again. It SHALL NOT lower a version while larger changes remain unreleased. Both branches SHALL read the files directly.

Pull request CI SHALL run the same version bump check against `main` before tests.

On `dev`, the pipeline SHALL fail before building or testing when Go code changed since `main` and `VERSION` is not greater than `main`'s version. It SHALL also fail before building or testing when `chart/` changed since `main` and `chart/Chart.yaml` version is not greater than `main`'s chart version.

On `main`, the pipeline SHALL fail before building or testing when Go code changed since the previous `main` commit and `VERSION` is not greater than the previous `VERSION`. It SHALL also fail before building or testing when `chart/` changed since the previous `main` commit and `chart/Chart.yaml` version is not greater than the previous chart version.

A dev release SHALL prepend `v` to `VERSION` and append `-d<d>`. It SHALL append `-d<d>` to the chart version. The dev number SHALL be one more than the newest dev tag's number, or 1 when no dev tag exists. It SHALL make every dev version unique.

#### Scenario: Patch change
- GIVEN `main` has `VERSION` set to `1.2.3` and the combined app change is a patch
- WHEN a pull request updates `VERSION`
- THEN the version is `1.2.4` and the prod version is `v1.2.4`

#### Scenario: Minor change
- GIVEN `main` has `VERSION` set to `1.2.3` and the combined app change is a minor change
- WHEN a pull request updates `VERSION`
- THEN the version is `1.3.0` and the prod version is `v1.3.0`

#### Scenario: Major change
- GIVEN `main` has `VERSION` set to `1.2.3` and the combined app change is a major change
- WHEN a pull request updates `VERSION`
- THEN the version is `2.0.0` and the prod version is `v2.0.0`

#### Scenario: No prod tag
- GIVEN no prod tag, no dev tag, and `VERSION` is `0.1.0`
- WHEN the pipeline computes the version
- THEN the prod version is `v0.1.0`
- AND the dev version is `v0.1.0-d1`

#### Scenario: Dev version increments the newest dev tag
- GIVEN `VERSION` is `1.2.4` and the newest dev tag is `v1.2.4-d42`
- WHEN the pipeline computes the dev version
- THEN the dev release version is `v1.2.4-d43`

#### Scenario: Dev builds share the base
- GIVEN `VERSION` is `1.3.0` and the newest dev tag is `v1.3.0-d42`
- WHEN the next dev build publishes
- THEN the dev release version is `v1.3.0-d43`

#### Scenario: Dev tags do not set the version
- GIVEN `VERSION` is `1.2.4` and a dev tag is `v9.9.9-d7`
- WHEN the pipeline computes the version
- THEN the prod version is `v1.2.4`

#### Scenario: Pull request covers pending dev changes
- GIVEN `main` has `VERSION` set to `1.2.3` and `dev` already holds `VERSION` set to `1.3.0`
- WHEN a pull request with a patch change updates `VERSION`
- THEN `VERSION` stays `1.3.0`
- AND the next dev release is `v1.3.0-d<d>`

#### Scenario: Patch pull request keeps the single dev bump
- GIVEN `main` has `VERSION` set to `1.2.3` and `dev` already holds `VERSION` set to `1.2.4`
- WHEN another pull request with a patch change updates `VERSION`
- THEN `VERSION` stays `1.2.4`

#### Scenario: Chart version stays when the chart does not change
- GIVEN `main` has `VERSION` set to `1.2.3` and `chart/Chart.yaml` version `0.4.0`
- AND `dev` already holds `VERSION` set to `1.3.0`
- WHEN a pull request changes Go code and does not change the chart
- THEN `chart/Chart.yaml` version stays `0.4.0`

#### Scenario: Invalid version
- GIVEN `VERSION` is not semver
- WHEN the pipeline runs
- THEN it fails before building an image

#### Scenario: Invalid chart version
- GIVEN `chart/Chart.yaml` version is not semver
- WHEN the pipeline runs
- THEN it fails before building an image

#### Scenario: Chart version is independent
- GIVEN `VERSION` is `1.3.0` and `chart/Chart.yaml` holds `0.4.0`
- WHEN the pipeline runs
- THEN the version check passes

#### Scenario: Go code change without version bump
- GIVEN `main` has `VERSION` set to `1.2.3`
- AND `dev` changes Go code and keeps `VERSION` set to `1.2.3`
- WHEN the dev pipeline runs
- THEN it fails before building or testing

#### Scenario: Go code change with version bump
- GIVEN `main` has `VERSION` set to `1.2.3`
- AND `dev` changes Go code and sets `VERSION` to `1.2.4`
- WHEN the dev pipeline runs
- THEN the version bump check passes

#### Scenario: Chart change without version bump
- GIVEN `main` has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND `dev` changes `chart/` and keeps the chart version at `0.4.0`
- WHEN the dev pipeline runs
- THEN it fails before building or testing

#### Scenario: Chart change with version bump
- GIVEN `main` has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND `dev` changes `chart/` and sets the chart version to `0.4.1`
- WHEN the dev pipeline runs
- THEN the version bump check passes

#### Scenario: Pull request Go code change without version bump
- GIVEN `main` has `VERSION` set to `1.2.3`
- AND a pull request changes Go code and keeps `VERSION` set to `1.2.3`
- WHEN CI runs
- THEN it fails before tests

#### Scenario: Pull request chart change without version bump
- GIVEN `main` has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND a pull request changes `chart/` and keeps the chart version at `0.4.0`
- WHEN CI runs
- THEN it fails before tests

#### Scenario: Prod Go code change without version bump
- GIVEN the previous `main` commit has `VERSION` set to `1.2.3`
- AND the new `main` commit changes Go code and keeps `VERSION` set to `1.2.3`
- WHEN the prod pipeline runs
- THEN it fails before building or testing

#### Scenario: Prod Go code change with version bump
- GIVEN the previous `main` commit has `VERSION` set to `1.2.3`
- AND the new `main` commit changes Go code and sets `VERSION` to `1.2.4`
- WHEN the prod pipeline runs
- THEN the version bump check passes

#### Scenario: Prod chart change without version bump
- GIVEN the previous `main` commit has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND the new `main` commit changes `chart/` and keeps the chart version at `0.4.0`
- WHEN the prod pipeline runs
- THEN it fails before building or testing

#### Scenario: Prod chart change with version bump
- GIVEN the previous `main` commit has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND the new `main` commit changes `chart/` and sets the chart version to `0.4.1`
- WHEN the prod pipeline runs
- THEN the version bump check passes

### Requirement: Tag Protection

The repository SHALL protect prod tags with a tag ruleset. The ruleset SHALL include `v*` and exclude `v*-d*`. It SHALL restrict updates, restrict deletions, and block force pushes. It SHALL allow creations so the pipeline can create tags. Dev tags SHALL stay unprotected so dev releases can create them.

#### Scenario: Prod tag is immutable
- GIVEN the tag ruleset
- WHEN a user moves or deletes prod tag `v1.3.0`
- THEN GitHub rejects the push

#### Scenario: Dev tag is created
- GIVEN the tag ruleset
- WHEN a dev release creates `v1.3.0-d42`
- THEN GitHub accepts the push

### Requirement: Release Pipeline

The repository SHALL have a `dev` branch and a `main` branch. An hourly schedule SHALL publish a dev release for the `dev` tip when it has no dev tag. A push to `main` SHALL publish a prod release. The pipeline SHALL:

* Read `VERSION` and the `chart/Chart.yaml` version, and check both are semver
* On `dev`, require a `VERSION` bump for Go code changes and a chart version bump for chart changes since `main` before testing
* On `main`, require a `VERSION` bump for Go code changes and a chart version bump for chart changes since the previous `main` commit before testing
* On `dev`, prepend `v` to `VERSION` and append `-d<d>` to both versions with one more than the newest dev tag's number
* On `main`, prepend `v` to `VERSION` and use the chart version as written
* Build the image for linux/amd64
* Run the kind suite against the built image
* Scan the image with Trivy and stop on a high or critical vulnerability
* Push the image to GHCR
* Package and push the Helm chart to GHCR
* Create the Git tag and GitHub release for the pushed commit after the push succeeds

The release SHALL name the published image and chart. The pipeline SHALL authenticate to GHCR with the repository `GITHUB_TOKEN` and pin every action by commit SHA. See [Testing](../docs/testing.md).

#### Scenario: Dev build publishes a dev release
- GIVEN a `dev` tip with no dev tag, `VERSION` set to `1.3.0`, `chart/Chart.yaml` version `0.4.0`, and the newest dev tag `v1.3.0-d41`, that passes the kind suite and the scan
- WHEN the hourly pipeline completes
- THEN GHCR holds the `1.3.0-d42` and `dev` tags
- AND GHCR holds chart `0.4.0-d42`
- AND a prerelease `v1.3.0-d42` names the published image

#### Scenario: Each dev build publishes a new version
- GIVEN a dev release `v1.3.0-d42` and a new commit on `dev`
- WHEN the hourly pipeline runs
- THEN GHCR holds the `1.3.0-d43` and `dev` tags
- AND a prerelease `v1.3.0-d43` names the published image
- AND `v1.3.0-d42` keeps its commit

#### Scenario: Dev tip with a dev tag publishes nothing
- GIVEN the `dev` tip already has a dev tag
- WHEN the hourly pipeline runs
- THEN it does not build an image, push an image, or create a release

#### Scenario: Main push publishes a prod release
- GIVEN a push to `main` with `VERSION` set to `1.3.0` and `chart/Chart.yaml` version `0.4.0`, that passes the kind suite and the scan
- WHEN the pipeline completes
- THEN GHCR holds the `1.3.0` and `latest` tags
- AND a GitHub release `v1.3.0` names the published image
- AND GHCR holds chart `0.4.0`

#### Scenario: Main publishes without a dev release at the commit
- GIVEN no dev tag at the pushed `main` commit
- WHEN a push to `main` runs the pipeline
- THEN it publishes the version from `VERSION`

#### Scenario: High vulnerability stops the push
- GIVEN an image with a high or critical vulnerability
- WHEN the pipeline runs
- THEN it stops before pushing the image

#### Scenario: Failed kind suite stops the push
- GIVEN the kind suite fails against the built image
- WHEN the pipeline runs
- THEN it does not push the image
- AND it does not create a release

### Requirement: Promotion

A prod release SHALL be promoted from a dev release by merging `dev` into `main`. The `just release` recipe SHALL perform the merge.

The recipe SHALL refuse to merge when the working tree is dirty, when `dev` does not contain `main`, when Go code changed since `main` and `VERSION` on `dev` is not greater than `VERSION` on `main`, when `chart/` changed since `main` and `chart/Chart.yaml` on `dev` is not greater than on `main`, or when the `dev` tip has no dev release tag.

#### Scenario: Promote a dev release
- GIVEN `dev` holds the commit for dev release `v1.3.0-d42` and the newest prod tag is `v1.2.3`
- WHEN the maintainer runs `just release`
- THEN `main` fast-forwards to `dev`
- AND the push to `main` publishes prod release `v1.3.0`

#### Scenario: Promotion uses the dev tip
- GIVEN dev releases `v1.3.0-d41` and `v1.3.0-d42`
- WHEN the maintainer runs `just release`
- THEN `main` fast-forwards to the `v1.3.0-d42` commit
- AND the push to `main` publishes the version from `VERSION`

#### Scenario: Nothing to promote
- GIVEN `VERSION` on `dev` equals `VERSION` on `main`
- WHEN the maintainer runs `just release`
- THEN it exits non-zero without merging

#### Scenario: Dev is behind main
- GIVEN `main` holds a commit that `dev` does not contain
- WHEN the maintainer runs `just release`
- THEN it exits non-zero without merging

#### Scenario: Dev tip is not released
- GIVEN the `dev` tip has no dev release tag
- WHEN the maintainer runs `just release`
- THEN it exits non-zero without merging

#### Scenario: Chart change without a chart version bump
- GIVEN `main` has `VERSION` set to `1.2.3` and `chart/Chart.yaml` set to `0.4.0`
- AND `dev` changes `chart/` and keeps the chart version at `0.4.0`
- WHEN the maintainer runs `just release`
- THEN it exits non-zero without merging

### Requirement: Version Before Pull Request

`AGENTS.md` SHALL instruct agents to update `VERSION` and `chart/Chart.yaml` independently and commit each changed version before posting each pull request. Bump the chart version only when the chart changes. The agent SHALL compare the pull request and the unreleased changes already on `dev` with `main`. It SHALL compute each version from its value on `main`, set the highest level each combined change needs, and keep a version when `dev` already holds it.

#### Scenario: Agent sets the app version
- GIVEN an agent about to post a pull request that changes Go code
- WHEN it follows `AGENTS.md`
- THEN it compares the pull request and the pending `dev` changes with `main`
- AND it computes `VERSION` from `main`
- AND it sets the highest level the combined app change needs
- AND it does not bump `VERSION` again when `dev` already holds it
- AND it writes `VERSION` and commits it before posting the pull request

#### Scenario: Agent bumps the chart version only when the chart changes
- GIVEN an agent about to post a pull request that does not change the chart
- WHEN it follows `AGENTS.md`
- THEN it leaves the `chart/Chart.yaml` version at its value on `main`
- AND it does not commit a chart version change

#### Scenario: Agent sets the chart version
- GIVEN an agent about to post a pull request that changes the chart
- WHEN it follows `AGENTS.md`
- THEN it compares the pull request and the pending `dev` chart changes with `main`
- AND it computes the chart version from `main`, independently of `VERSION`
- AND it sets the highest level the combined chart change needs
- AND it writes and commits `chart/Chart.yaml` before posting the pull request

### Requirement: Install

Octoba SHALL document install in `docs/install.md`. `README.md` SHALL link it and the document SHALL link the rules it depends on.

Install SHALL require:

* A Kubernetes cluster with Argo Workflows and the `CronWorkflow` CRD for schedules
* NATS with JetStream and the stream described in [Cluster Config](cluster-config.md#requirement-nats-stream)
* The NATS Secret described in [Cluster Config](cluster-config.md#requirement-connection-settings)
* The Octoba namespace and every repo namespace

Install SHALL follow these steps:

1. Install the CLI.
2. Create the Octoba namespace, the repo namespaces, the NATS Secret, and the stream.
3. Run `octoba bootstrap` to check the Secret and stream.
4. Install the Helm chart with `repoNamespaces`, NATS, limits, image, and optional cert-manager and webhooks values.
5. Build each workflow image with the `octoba` binary, `git`, and `gh`.
6. Add `.octoba/config.yaml` to each repository and run `octoba apply`.
7. Enable webhooks in the chart when the cluster receives GitHub webhooks. Define webhook routes in repository configs. The controller adds the webhook subjects and writes the routes.

#### Scenario: Fresh install
- GIVEN the install prerequisites
- WHEN the user follows the install steps
- THEN the chart uses the release image
- AND a dispatched message creates a workflow that publishes its output

#### Scenario: Install docs cover every step
- GIVEN `docs/install.md`
- WHEN the user reads it
- THEN it lists the prerequisites and all seven install steps
- AND it links the rules for each step

#### Scenario: Missing prerequisite
- GIVEN no NATS stream
- WHEN the user runs `octoba bootstrap`
- THEN it exits non-zero with an error naming the stream

#### Scenario: Missing namespace
- GIVEN no namespace for a `repoNamespaces` entry
- WHEN the user installs the chart
- THEN the install fails
- AND the chart creates no resource in the missing namespace

### Requirement: Upgrade

Octoba SHALL document upgrade in `docs/upgrade.md`. Upgrade SHALL follow these steps:

1. Install the new CLI.
2. Upgrade the Helm chart with the new chart version. It installs the new CRD and controller.
3. Run `octoba apply` to rewrite each `OctobaConfig` and wait for `Ready`.
4. Rebuild work images with the new binary when moving to a new major version.
5. Delete nothing.

The chart and commands SHALL replace resources in place. Workflows already created SHALL keep the image they started with. The new controller SHALL process messages already in the stream. The controller and webhook gateway SHALL run the same version after the upgrade. The CRD is alpha, so apply SHALL rewrite each config after the chart upgrade.

`docs/upgrade.md` SHALL tell the user that the repository config `workflows` map is now `triggers` and that a config that still uses `workflows` fails with an error naming `triggers`. It SHALL tell the user to add `schedule` entries for cron workflows and to install Argo Workflows with the `CronWorkflow` CRD before applying a schedule.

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
- WHEN the new controller starts
- THEN it creates Workflows for them

#### Scenario: Old config fails with the rename
- GIVEN a repository config that still uses `workflows`
- WHEN the user runs `octoba apply` after the upgrade
- THEN the command fails with an error naming `triggers`

#### Scenario: Schedule is added after the upgrade
- GIVEN an upgraded chart with the `CronWorkflow` CRD
- AND a repository config with a `schedule` entry
- WHEN the user runs `octoba apply`
- THEN the controller creates the schedule CronWorkflow and reports `Ready=True`

#### Scenario: Both services move together
- GIVEN an upgrade from one version to another
- WHEN the user follows the upgrade steps
- THEN the controller and webhook gateway run the new version
- AND neither keeps the old version

### Requirement: Release Verification

The kind suite SHALL build the image, load it into the cluster, install the chart, and run the CLI. It SHALL prove chart install, bootstrap check, apply, status, dispatch, work, schedule, webhook subjects and routes, delete, and replay as one flow. It SHALL use the built image for the controller and the webhook gateway. Its work image SHALL include the binary from the built image, `git`, and `gh`. See [Testing](../docs/testing.md).

#### Scenario: Suite uses the built image
- GIVEN the kind suite
- WHEN it installs Octoba
- THEN the controller and webhook gateway run the built image
- AND the work image holds the same binary
- AND the work image holds `git` and `gh`

#### Scenario: Full flow passes
- GIVEN the kind suite
- WHEN it runs
- THEN chart install, bootstrap check, apply, dispatch, work, schedule, webhook subjects and routes, delete, and replay pass
