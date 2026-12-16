#!/usr/bin/env bash
set -euo pipefail
version="${1:-${VERSION:-dev}}"
version="$(printf '%s' "$version" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')"
build="${version:-dev}"
tag="${build#v}"
podman build --platform linux/amd64 --file Containerfile --build-arg "VERSION=${build}" --tag "ghcr.io/zon/octoba:${tag}" --tag ghcr.io/zon/octoba:latest .
podman run --rm "ghcr.io/zon/octoba:${tag}" --version
podman run --rm "ghcr.io/zon/octoba:${tag}" --help > /dev/null
