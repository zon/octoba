Apply a major version bump

The `bump` file already held `major`, which covers the breaking CLI, config, and cluster-resource changes on the branch. The release pipeline derives the image and chart versions from `bump`, so no other versioned file needed a separate edit.

No tests were added because this item only sets the release bump. Ran `go test ./...`.

octoba-config-controller-8xCOQDU
