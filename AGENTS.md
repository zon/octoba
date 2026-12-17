Read the [README](README.md) before starting any work.

We use Ralph to run coding projects. Run `ralph --help` to learn more.

## Releases

Set `VERSION` at the repository root to the next prod app release and `version` in `chart/Chart.yaml` to the next prod chart release. The app and chart versions are independent. Bump the chart version only when the chart changes. Commit each changed version before posting each pull request.

Compute each version from its value on `main`, not from the version already on `dev`. Increment `main`'s major, minor, or patch number once to match the whole change from `main` to `dev`, including this pull request plus any changes already on `dev` that have not shipped. Set the highest level that combined change needs. If `dev` already holds that version, keep it and do not bump it again. A smaller pull request does not lower it while larger changes are still unreleased:

* major — breaking change to the CLI, config format, chart values, or cluster resources
* minor — new backward-compatible behavior or chart feature
* patch — fixes and other backward-compatible changes to existing behavior

See [Release Design](docs/design/release.md#version-file) for how the pipeline uses the files.

## Zpecs

* [Milestones](docs/milestones.md) - High level objectives
* [Regressions](regressions.md) - How to organize and resolve bugs and problems found during other work
* [Code](docs/zpecs/code.md) - Read before writing code
  * [Architecture](docs/zpecs/architecture.md) - Read before planning code structure
  * [Dependencies](docs/zpecs/dependencies.md) - Read before adding, changing, or updating code dependencies
  * [Containers](docs/zpecs/containers.md) - Read before building or delivering a container image
* [Prose](docs/zpecs/prose.md) - Read before writing any kind of prose
* [Prompts](docs/zpecs/prompts.md) - Read before writing an agent prompt
* [Spec](docs/zpecs/specs.md) - Read before writing a spec
* [Project](docs/zpecs/project.md) - Read before writing a project
* [Glossary](docs/zpecs/glossary.md) - Read when a term is unclear
* [Process](docs/zpecs/process.md) - Read before planning milestones, projects, or regressions
* [Design](docs/zpecs/design.md) - Read before writing a high level design doc
