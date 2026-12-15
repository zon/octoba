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
    #!/usr/bin/env bash
    set -euo pipefail
    repository="${OCTOBA_E2E_IMAGE_REPOSITORY:-ghcr.io/zon/octoba}"
    tag="${OCTOBA_E2E_IMAGE_TAG:-e2e}"
    work_repository="${OCTOBA_E2E_WORK_IMAGE_REPOSITORY:-${repository}-work}"
    work_tag="${OCTOBA_E2E_WORK_IMAGE_TAG:-${tag}}"
    if [[ -z "${OCTOBA_E2E_IMAGE_REPOSITORY:-}" || -z "${OCTOBA_E2E_IMAGE_TAG:-}" ]]; then
        podman build --platform linux/amd64 --file Containerfile --build-arg VERSION="${VERSION:-dev}" --tag "${repository}:${tag}" .
    fi
    if [[ -z "${OCTOBA_E2E_WORK_IMAGE_REPOSITORY:-}" || -z "${OCTOBA_E2E_WORK_IMAGE_TAG:-}" ]]; then
        podman build --platform linux/amd64 --file e2e/Containerfile.work --build-arg RELEASE_IMAGE="${repository}:${tag}" --tag "${work_repository}:${work_tag}" e2e
    fi
    OCTOBA_E2E_IMAGE_REPOSITORY="${repository}" OCTOBA_E2E_IMAGE_TAG="${tag}" \
    OCTOBA_E2E_WORK_IMAGE_REPOSITORY="${work_repository}" OCTOBA_E2E_WORK_IMAGE_TAG="${work_tag}" \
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
    bump="$(git show origin/dev:bump | tr -d '[:space:]')"
    case "$bump" in
        major|minor|patch) ;;
        *)
            echo "error: bump on dev must be major, minor, or patch, got '$bump'" >&2
            exit 1
            ;;
    esac
    if ! git tag --points-at origin/dev | grep -qE '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-d[1-9][0-9]*$'; then
        echo "error: dev tip has no dev release; wait for its push to finish" >&2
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
