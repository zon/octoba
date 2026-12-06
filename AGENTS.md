Read the [README](README.md) before starting any work.

We use Ralph to run coding projects. Run `ralph --help` to learn more.

## Releases

Pushes to `dev` publish dev releases. Pushes to `main` publish prod releases. `just release` promotes `dev` to prod by fast-forwarding `main` to `dev`. The `bump` file at the repo root sets the dev release version, and every dev push applies it. A prod release uses the dev version at the promoted commit without its `-dev` suffix. See [Release Design](docs/design/release.md#version).

Write `bump` before posting each pull request. Review what the pull request will change, then set the matching value:

* `major` — breaking change to the CLI, config format, or cluster resources
* `minor` — new backward-compatible behavior
* `patch` — fixes and other backward-compatible changes to existing behavior
* `none` — docs, tests, or tooling that need no release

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
