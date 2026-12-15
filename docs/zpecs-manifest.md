# Zpecs Manifest

`zpecs update` writes a `.zpecs` manifest into each target it manages. `docs/zpecs/.zpecs` records the standards documents and enabled features. `.opencode/.zpecs` records the skills and agents.

Each line is one entry:

* `doc <path>` — a standards document under `docs/zpecs/`
* `skill <path>` — a skill file under `.opencode/skills/`
* `agent <path>` — an agent file under `.opencode/agents/`
* `feature <name>` — an optional feature enabled by a docs run

The feature names are `orchestration`, `process`, and `design`. A docs run records one `feature <name>` line for each flag it enables: `--orchestration`, `--process`, or `--design`. A recorded feature stays on for later runs. The `feature design` and `feature process` entries in `docs/zpecs/.zpecs` are not file paths. They enable the design and process content.

The manifest is generated. Run `zpecs update` instead of editing it by hand. See the [Zpecs CLI](https://github.com/zon/specs/blob/main/docs/cli/README.md) for its commands and flags.
