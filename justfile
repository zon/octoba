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
    @./scripts/release.sh

# Build the release image and check the CLI runs.
image version=env_var_or_default("VERSION", "dev"):
    @./scripts/image.sh {{quote(trim(version))}}
