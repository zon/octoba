---
name: list-dependencies
description: Lists all dependencies in a repository as JSON. Use when the user asks to list, inventory, or export dependencies, create a dependencies JSON file, or find every package, image, action, tool, runtime, service, and version pin the repository declares or resolves.
---

# List Dependencies

Write one JSON list of every dependency in the repository.

## Definitions

- **Dependency** — a package, image, action, tool, runtime, service, or API version the repository declares, installs, or resolves.
- **Direct dependency** — one the repository declares or pins itself, including entries a manifest marks as direct and version pins outside a manifest.
- **Transitive dependency** — one that comes through another dependency, including entries a manifest marks as indirect or a lock file resolves for another package.
- **Version pin** — a version set outside a package manifest, such as a base image tag, CI action, tool version, runtime version, or API version.
- **Unpinned** — a dependency with no version, or a floating tag such as `latest`.

## Output

Write a JSON array to `docs/dependencies/current.json`. Use another path when the user names one. Create the parent directory when it does not exist.

Each entry has these fields:

- `name` — the dependency identifier without its version, such as a module path, package name, image repository, or `owner/repo` action.
- `version` — the resolved version when a lock file selects one, otherwise the declared version, tag, digest, or constraint. Use `null` when unpinned.
- `type` — a short lowercase identifier for the kind of dependency, such as `go`, `npm`, `python`, `cargo`, `container`, `github-action`, `helm`, `tool`, `runtime`, `service`, or `api`.
- `direct` — `true` for a direct dependency and `false` for a transitive one.
- `sources` — the repository-relative paths that declare or resolve it, sorted and unique.

Example:

```json
[
  {
    "name": "github.com/alecthomas/kong",
    "version": "v1.17.0",
    "type": "go",
    "direct": true,
    "sources": ["go.mod"]
  },
  {
    "name": "golang",
    "version": "1.27.5-alpine3.25@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d",
    "type": "container",
    "direct": true,
    "sources": ["Containerfile"]
  }
]
```

## Steps

1. **Find dependency sources.** List tracked files with `git ls-files` so ignored directories such as `node_modules` and `vendor` do not add noise. Read every manifest, lock file, container file, CI workflow, Helm chart, language version file, and install or infrastructure script. Include development, test, build, optional, and peer dependencies.

2. **Collect every dependency.** Include direct and transitive dependencies the repository declares or resolves. Include version pins outside manifests, such as base images, CI actions, installed tools, runtime versions, service versions, and dated API versions. Include unpinned dependencies with a `null` version. Leave out the repository's own module, package, chart, image, or application.

3. **Use selected versions.** When a lock file lists a resolved version, record that version. When a lock file contains stale versions or hash-only entries that are not selected in the dependency graph, leave them out. Use the package manager's resolved graph when it is available, such as `go list -m all`, `npm ls --all --json`, or `cargo metadata`. When no resolved version exists, keep the declared version or constraint.

4. **Merge duplicates.** Store one entry per distinct `(type, name, version)`. Merge its `sources`, sorted and unique. Set `direct` to `true` when any source declares it directly.

5. **Sort the list.** Sort entries by `type`, then `name`, then `version`, with `null` before strings, so the file is stable across runs.

6. **Write and validate.** Write the JSON array to the output path with two-space indentation and a trailing newline. Validate it with a JSON parser, such as `python3 -m json.tool docs/dependencies/current.json > /dev/null` or `jq empty docs/dependencies/current.json`. If the repository has no dependencies, write `[]`.

7. **Report** the output path and the number of dependencies written. Name any file that could not be read or parsed.

## Blocking behavior

- **A manifest or lock file cannot be read or parsed** — report the path and the error. Do not omit it silently.
- **A dependency version cannot be determined** — keep the entry with the declared version, or `null` when none is declared, and note it in the report.
