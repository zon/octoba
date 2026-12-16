Read the [README](README.md) before starting any work.

We use Ralph to run coding projects. Run `ralph --help` to learn more.

## Releases

Set `VERSION` at the repository root and `version` in `chart/Chart.yaml` to the next prod release, then commit both before posting each pull request. Set the version relative to `main`: increment the major, minor, or patch number to match the whole change from `main` to `dev`, including this pull request plus any changes already on `dev` that have not shipped. Set the highest level that combined change needs. A smaller pull request does not lower it while larger changes are still unreleased:

* major — breaking change to the CLI, config format, or cluster resources
* minor — new backward-compatible behavior
* patch — fixes and other backward-compatible changes to existing behavior

See [Release Design](docs/design/release.md#version-file) for how the pipeline uses the file.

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
