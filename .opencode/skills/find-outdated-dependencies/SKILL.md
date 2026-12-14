---
name: find-outdated-dependencies
description: Finds outdated dependencies in a repository and writes them to docs/dependencies/outdated.json. Generates docs/dependencies/current.json with the list-dependencies skill when it is missing or older than one day. Checks every dependency against its registry, release page, or image tags for a newer stable version. Use when the user asks to find, list, or check outdated dependencies, or asks which dependencies have updates.
---

# Find Outdated Dependencies

Write one JSON list of every outdated dependency in the repository.

## Definitions

- **Dependencies file** — `docs/dependencies/current.json`, as the `list-dependencies` skill writes it.
- **Dependency** — a package, image, action, tool, runtime, service, or API version the repository declares, installs, or resolves.
- **Resolved version** — the version in the dependency's `version` field.
- **Newest stable** — the highest version the registry, release page, or image tags publish that is not a prerelease.
- **Outdated** — a dependency whose resolved version is below the newest stable, whether or not the manifest's allowed range includes it.
- **Unpinned** — a dependency with no version, or a floating tag such as `latest`. It cannot be outdated.

## Output

Write a JSON array to `docs/dependencies/outdated.json`. Use another path when the user names one. Create the parent directory when it does not exist.

Each entry describes one outdated dependency:

- `name` — the dependency identifier from the dependencies file.
- `version` — the resolved version it uses now.
- `newest` — the newest stable version available.
- `type` — the dependency type, such as `go`, `npm`, `container`, or `github-action`.
- `direct` — `true` for a direct dependency and `false` for a transitive one.
- `sources` — the repository-relative paths from the dependencies file, sorted and unique.

Example:

```json
[
  {
    "name": "github.com/alecthomas/kong",
    "version": "v1.17.0",
    "newest": "v1.18.0",
    "type": "go",
    "direct": true,
    "sources": ["go.mod"]
  }
]
```

## Steps

1. **Ensure the dependencies file is fresh.** If `docs/dependencies/current.json` is missing, or its modification time is more than 24 hours old, invoke the `list-dependencies` skill to regenerate it. When the file is fresh, read it without regenerating it. Stop and report the error when the file cannot be created, read, or parsed.

2. **Check each dependency for updates.** Look up the newest stable version for each entry in the dependencies file. Use the registry for its type, its release page, or its image tags. A package manager's outdated command usually reports only versions inside the allowed range, so use it to find resolved versions, not to decide what is newest. Check direct and transitive dependencies, including version pins outside a manifest.

   Skip unpinned dependencies and prerelease versions. Include a [held back dependency](docs/zpecs/dependencies.md) when it is outdated, because it is still outdated. Updating is a separate decision.

3. **Record outdated entries.** Add an entry for each dependency whose resolved version is below the newest stable. Do not guess a version. When a check fails, report the dependency and the reason, and leave it out of the file.

4. **Sort the list.** Sort entries by `type`, then `name`, then `version`, matching the order of `docs/dependencies/current.json`, so the file is stable across runs.

5. **Write and validate.** Write the JSON array to the output path with two-space indentation and a trailing newline. Validate it with a JSON parser, such as `python3 -m json.tool docs/dependencies/outdated.json > /dev/null` or `jq empty docs/dependencies/outdated.json`. If no dependency is outdated, write `[]`.

6. **Report** the output path, the number of outdated dependencies written, and whether the dependencies file was regenerated. Name each dependency that could not be checked and why, and each unpinned dependency skipped.

## Blocking behavior

- **The dependencies file cannot be created or parsed** — report the path and the error and stop.
- **A dependency's newest version cannot be determined** — report the dependency and the reason, leave it out of the output, and continue with the other dependencies.
