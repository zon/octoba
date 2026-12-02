# Run unit tests.
test-unit:
    go test -race ./...

# Run unit and seam tests.
test-seam:
    go test -tags=seam -race ./...

# Run unit, seam, and integration tests.
test-integration:
    go test -tags=seam,integration -race ./...

# Run end-to-end tests. Needs a cluster.
test-e2e:
    go test -tags=e2e -race ./e2e/...

# Run the fast test layers.
test: test-seam

# Run every test layer.
test-all: test-integration test-e2e
