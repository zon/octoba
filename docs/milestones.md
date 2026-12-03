# Milestones

## Webhooks

`octoba webhooks` deploys the gateway. The gateway verifies GitHub signatures, filters events, and publishes webhook messages.

Done when a signed webhook in the end-to-end suite creates a message that a workflow consumes.

## Release

The project ships a container image and an installable release. The kind suite proves bootstrap, apply, dispatch, work, webhooks, delete, and replay together. Docs cover install and upgrade.

Done when `just test-e2e` passes on main, images publish, and the first version is tagged.
