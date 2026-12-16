# Run unit tests.
test-unit:
    go test -race ./...

# Run unit and seam tests.
test-seam:
    go test -tags=seam -race ./...

# Run unit, seam, and integration tests.
test-integration:
    go test -tags=seam,integration -race ./...

# Run end-to-end tests. Builds the release and work images, loads them into kind, and runs the suite.
test-e2e:
    go test -tags=e2e -race ./e2e/...

# Run the fast test layers.
test: test-seam

# Run every test layer.
test-all: test-integration test-e2e

# Install the CLI from this checkout.
install:
    go install ./cmd/octoba

# Trigger the dependency update workflow.
update:
    octoba publish octoba.update

# Trigger the review scan workflow.
review-scan:
    octoba publish octoba.review.scan

# Promote the dev release to prod by fast-forwarding main to dev. The push to main publishes the prod release.
release:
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

# Build the release image and check the CLI runs.
image version=env_var_or_default("VERSION", "dev"):
    #!/usr/bin/env bash
    set -euo pipefail
    version={{quote(trim(version))}}
    build="${version:-dev}"
    tag="${build#v}"
    podman build --platform linux/amd64 --file Containerfile --build-arg "VERSION=${build}" --tag "ghcr.io/zon/octoba:${tag}" --tag ghcr.io/zon/octoba:latest .
    podman run --rm "ghcr.io/zon/octoba:${tag}" --version
    podman run --rm "ghcr.io/zon/octoba:${tag}" --help > /dev/null
