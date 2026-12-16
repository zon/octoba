#!/usr/bin/env bash
set -euo pipefail
if [[ -n "$(git status --porcelain)" ]]; then
    echo "error: working tree is not clean" >&2
    exit 1
fi
git fetch --quiet origin dev main
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"$script_dir/check-version.sh" --require-bump origin/main origin/dev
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
