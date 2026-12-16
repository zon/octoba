#!/usr/bin/env bash
set -euo pipefail
if [[ -n "$(git status --porcelain)" ]]; then
    echo "error: working tree is not clean" >&2
    exit 1
fi
git fetch --quiet origin dev main
version="$(git show origin/dev:VERSION | tr -d '[:space:]')"
semver='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
if [[ ! "$version" =~ $semver ]]; then
    echo "error: VERSION on dev must be semver, got '$version'" >&2
    exit 1
fi
main_version="$(git show origin/main:VERSION 2>/dev/null | tr -d '[:space:]' || true)"
if [[ -z "$main_version" ]]; then
    prod_semver='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
    tag="$(git tag --list | grep -E "$prod_semver" | sort -V | tail -n 1 || true)"
    main_version="${tag#v}"
    main_version="${main_version:-0.0.0}"
fi
if [[ ! "$main_version" =~ $semver ]]; then
    echo "error: VERSION on main must be semver, got '$main_version'" >&2
    exit 1
fi
if [[ "$(printf '%s\n%s\n' "$main_version" "$version" | sort -V | tail -n 1)" == "$main_version" ]]; then
    echo "error: VERSION on dev ($version) must be greater than VERSION on main ($main_version)" >&2
    exit 1
fi
if ! git tag --points-at origin/dev | grep -qE '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-d[1-9][0-9]*$'; then
    echo "error: dev tip has no dev release; wait for the dev build" >&2
    exit 1
fi
git switch main
git pull --ff-only --quiet
if ! git merge-base --is-ancestor origin/main origin/dev; then
    echo "error: dev does not contain main; merge main into dev first" >&2
    exit 1
fi
git merge --ff-only origin/dev
git push origin main
