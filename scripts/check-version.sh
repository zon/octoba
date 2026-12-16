#!/usr/bin/env bash
set -euo pipefail

require_bump=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        --require-bump)
            require_bump=true
            shift
            ;;
        -h|--help)
            echo "usage: $0 [--require-bump] <base-ref> [head-ref]" >&2
            exit 0
            ;;
        -*)
            echo "error: unknown option: $1" >&2
            exit 1
            ;;
        *)
            break
            ;;
    esac
done
if [[ $# -lt 1 || $# -gt 2 ]]; then
    echo "usage: $0 [--require-bump] <base-ref> [head-ref]" >&2
    exit 1
fi

base_ref="$1"
head_ref="${2:-HEAD}"

die() {
    echo "error: $*" >&2
    exit 1
}

if ! git rev-parse -q --verify "$base_ref^{commit}" > /dev/null; then
    die "Cannot find base commit '$base_ref' to check version bumps"
fi
if ! git rev-parse -q --verify "$head_ref^{commit}" > /dev/null; then
    die "Cannot find head commit '$head_ref' to check version bumps"
fi

read_app_version() {
    git show "$1:VERSION" 2>/dev/null | tr -d '[:space:]' || true
}

read_chart_version() {
    git show "$1:chart/Chart.yaml" 2>/dev/null | sed -n 's/^version:[[:space:]]*//p' | head -n 1 | tr -d '[:space:]"' || true
}

semver='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
prod='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

app_version="$(read_app_version "$head_ref")"
if [[ ! "$app_version" =~ $semver ]]; then
    die "VERSION on $head_ref must be semver, got '$app_version'"
fi
chart_version="$(read_chart_version "$head_ref")"
if [[ "$chart_version" != "$app_version" ]]; then
    die "chart/Chart.yaml version '$chart_version' must match VERSION '$app_version'"
fi

base_app_version="$(read_app_version "$base_ref")"
if [[ -z "$base_app_version" ]]; then
    tag="$(git tag --list | grep -E "$prod" | sort -V | tail -n 1 || true)"
    base_app_version="${tag#v}"
    base_app_version="${base_app_version:-0.0.0}"
fi
if [[ ! "$base_app_version" =~ $semver ]]; then
    die "VERSION on $base_ref must be semver, got '$base_app_version'"
fi
base_chart_version="$(read_chart_version "$base_ref")"
base_chart_version="${base_chart_version:-$base_app_version}"

version_gt() {
    [[ "$1" != "$2" ]] && [[ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1)" == "$1" ]]
}

if [[ -n "$(git diff --name-only "$base_ref...$head_ref" -- '*.go')" ]] && ! version_gt "$app_version" "$base_app_version"; then
    die "Go code changed since $base_ref; bump VERSION above '$base_app_version'"
fi
if [[ -n "$(git diff --name-only "$base_ref...$head_ref" -- chart)" ]] && ! version_gt "$chart_version" "$base_chart_version"; then
    die "Chart changed since $base_ref; bump chart/Chart.yaml version above '$base_chart_version'"
fi
if [[ "$require_bump" == true ]] && ! version_gt "$app_version" "$base_app_version"; then
    die "VERSION on $head_ref ($app_version) must be greater than VERSION on $base_ref ($base_app_version)"
fi
