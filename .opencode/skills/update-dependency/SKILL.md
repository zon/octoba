---
name: update-dependency
description: Updates one outdated dependency item from find-outdated-dependencies to its newest stable version, reads release notes, verifies the change, and opens or updates its pull request in container mode. Uses one update/<dependency> branch per dependency and does nothing when its open pull request is already at the latest version. Use when a workflow receives an outdated dependency item or the user asks to update, upgrade, or bump one dependency.
---

# Update Dependency

Apply one dependency update from an outdated dependency item, so the change stays small enough to review.

## Definitions

- **Dependency item** — one JSON object from the `find-outdated-dependencies` skill. It has `name`, `version`, `newest`, `type`, `direct`, and `sources`.
- **Direct dependency** — one the project declares for itself. A transitive dependency comes through another dependency, so the project cannot update it on its own.
- **Allowed range** — the versions a manifest constraint accepts.
- **Resolved version** — the version a lock file or pin selects. A lock file is part of the dependency, not a build artifact.
- **Newest stable** — the highest version the registry publishes that is not a prerelease.
- **Outdated** — a dependency whose resolved version is below the newest stable, whether or not the allowed range includes it.
- **Unpinned** — a dependency with no version, or a floating tag such as `latest`. It cannot be outdated.
- **Held back** — a dependency the project keeps at its current version on purpose, as [docs/zpecs/dependencies.md](docs/zpecs/dependencies.md) describes.
- **Update branch** — `update/<dependency>`, lowercased, with every run of characters other than ASCII letters, digits, `.`, `_`, and `-` replaced by `-`, and leading or trailing `-` trimmed. It has no version suffix.

## Container mode

Both scripts sit beside `SKILL.md`. Run `sh scripts/in-kubernetes.sh` from that directory. It prints `true` when `KUBERNETES_SERVICE_HOST` has a value, and `false` otherwise. Container mode applies only when it prints `true`.

## Input

In a workflow, read the dependency item from `/inputs/body.json`. When the user names an item path or gives the item fields, use that. When the user asks to update a dependency without an item, run the `find-outdated-dependencies` skill and use the entry with that name, or the first direct outdated entry when the user names none.

## Steps

1. **Read the item.** Read the dependency item. Stop and report when `direct` is false, because a transitive dependency updates through its parent. Stop and report when an item lacks `name`, `version`, `newest`, or `sources`.

2. **Find the update branch in container mode.** Compute the update branch from the item. Run `sh scripts/open-update-prs.sh <branch>`. It prints the number, branch, and URL of each open pull request whose branch is `<branch>`. When it prints a line, check out that pull request branch with `gh pr checkout <number>` and keep the pull request number and URL so the update changes the existing pull request. When it prints nothing, continue on the base branch. When the script fails, report the error and stop.

3. **Check the current version.** Read the dependency in each source path and the manifest or lock file that controls it. When the resolved version is already at or above `newest`, report that the dependency already has the latest version and stop. When an open pull request was found, report that its pull request already has the latest version. When the dependency is held back as [docs/zpecs/dependencies.md](docs/zpecs/dependencies.md) describes, skip it and report the held back entry.

4. **Read the release notes.** Read the changelog for every skipped version from the resolved version through `newest`. Note each breaking change and check whether the repository uses what it breaks. A major version is a reason to read closely, not a verdict on its own.

5. **Check compatibility.** Find what the new version works with, such as runtimes, platforms, and the dependencies that run beside it or build on it. Release notes and documentation often list them. Compare each with the version the repository uses. When one does not match, skip this dependency and report the skipped dependency and the reason. When the mismatch will last, add the dependency to the project's held back list, with why and when to lift the hold.

6. **Apply the update.**
   - Update the manifest and lockfile with the package manager, not by hand.
   - Update a pin outside a manifest in the file that sets it, and in every place that repeats it. When copies of one pin already disagree, align every copy to the new version.
   - Fix the code the update breaks.
   - When that fix changes a component boundary, public API, or data model, the change is significant. Write a spec and project as described in [docs/zpecs/specs.md](docs/zpecs/specs.md) and [docs/zpecs/project.md](docs/zpecs/project.md), and a design under `docs/design`, before coding it.
   - Otherwise the change is small. Add no design, spec, or project. An update that passes verification without a code change is small, even across a major version.
   - Follow the repository's rules for changelogs and version bumps.

7. **Verify.** Run the build and tests, and fix what the update breaks before reporting. When the update changes a container image or a tool in it, build the image before reporting.

8. **Push the update in container mode.** When files changed and an open pull request was found, commit and push to its branch so the existing pull request updates. When files changed and no open pull request was found, create the update branch, commit and push it, and open a pull request. When nothing changed, push nothing and open no pull request.

9. **Report** the dependency, the old and new versions, whether the change was small or significant, and the verification result. Also list every unpinned dependency, every pin whose copies disagreed, every dependency skipped as incompatible, and every held back dependency. In container mode, also report the new or updated pull request URL, or that the pull request already has the latest version or nothing changed.
