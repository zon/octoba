# Testing

Test each behavior at the lowest layer that can prove it. Most tests should run without a cluster or NATS.

## Layers

| Layer | Covers | Needs | Command | Runs |
| --- | --- | --- | --- | --- |
| Unit | Config, naming, subject matching, start position, outputs, dead letters | Nothing | `just test-unit` | Every change |
| Seam | Controller state machine, `work`, webhooks, `validate` | Fakes | `just test-seam` | Every change |
| Integration | Kubernetes and NATS behavior | API server, NATS server | `just test-integration` | Pull requests |
| End to end | Deployed components | kind, Argo Workflows | `just test-e2e` | Dev and main |

Each command runs its layer and the layers below it. `just test` runs the fast layers. `just test-all` runs every layer.

## Test Tags

Unit test files have no build tag. Seam test files start with `//go:build seam`. Integration test files start with `//go:build integration`. End-to-end test files start with `//go:build e2e` and live in `e2e/`.

## Design for Tests

Split each command into a pure plan and a thin executor. The plan reads config and existing resources and returns ordered operations. Test the plan directly. The executor only performs client calls.

Keep these boundaries behind interfaces so tests can replace them:

* Kubernetes client
* JetStream
* Workflow creator
* Clock
* Command runner

Inject the clock and any hash seed. A test must not depend on the current time or a random value.

## Unit Tests

Unit tests carry most of the suite. Cover the rules in [Config](design/experience/config.md), [Commands](design/experience/commands.md), and [Consumers](design/experience/consumers.md):

* Config defaults and every validation error
* Repository and workflow names, including the 63 character limit and collisions
* Subject matching, coverage between patterns, and filter reduction
* Activation sequences and the start position
* Output environment variables, file paths, and input mapping
* The dead-letter envelope and headers
* Rendered Kubernetes objects

Decode rendered resources into typed objects and assert their fields. Keep one golden file per resource kind to catch unexpected churn. Do not compare whole manifests as strings.

Use table-driven tests. Fuzz config parsing, subject matching, and name normalization.

## Seam Tests

Drive the controller against fakes. Cover every case in [Startup](design/experience/consumers.md#startup), and the replace steps with a crash before and after the status write. Add epoch mismatch, config deletion, re-apply, replay, retry, deadline, abandon, and a failed dead-letter publish.

Test the authoring config conversion to `OctobaConfig`. Cover every shorthand, default workflow name, and invalid field. Test the controller status reasons for a missing Secret, a rejected subject, and a namespace without access.

Test [`octoba work`](design/experience/work.md) with a temporary directory and a fake runner. Cover exit codes 0, 1, and 3, a missing output with and without a default, an empty output, invalid JSON, a payload that is too large, and the message ID.

Test the [webhook gateway](design/experience/webhooks.md) with `httptest`. Cover each response code, URI normalization, route selection and reloads, independent event and filter evaluation, multi-subject publishing, header copying, HMAC verification, message IDs, and store failures.

Test [`octoba validate`](design/experience/commands.md#octoba-validate-subject-file) with files, standard input, a payload limit, and each exit code.

Run seam tests with `-race`.

## Integration Tests

Use `envtest` for behavior that fakes do not reproduce: label selectors, name conflicts, and the stream update lease.

Run a real `nats-server -js` to test stream subjects, consumer settings, `duplicate_window`, and `GetMsg`.

Add one path test that applies a fixture, dispatches a message, runs work, and checks the output and dead letter. Keep integration tests behind `//go:build integration`.

## End-to-End Tests

Run a small smoke suite on kind with Argo Workflows and Helm installed:

* Install the Helm chart with `webhooks.enabled`, a webhook TLS Secret, and a repo Secret
* `octoba apply` with a repository fixture that has a webhook, and wait for `Ready`
* Check that the controller adds the webhook subject and route
* Publish a message and check for the Workflow and its output
* Send a signed webhook through the gateway
* `octoba delete` and check that the route is removed while the subject stays
* Replay a message

Keep this suite to the few cases that prove the Deployments, RBAC, Secrets, and Argo wiring work. The files live in `e2e/` with `//go:build e2e`.

## Traceability

Each [spec](zpecs/specs.md) scenario should map to at least one test. Name the test after the scenario so a failure points back to the spec.

## Continuous Integration

Run on every pull request:

```sh
just test
just test-integration
go vet ./...
staticcheck ./...
```

Run `just test-e2e` and longer fuzz targets on main and dev. Use short fuzz runs on pull requests.

Treat coverage as a signal for the controller and apply conversion. Do not set a global coverage target.

## Related

* [Code Guidelines](zpecs/code.md) — how to write the code under test
* [Development Process](zpecs/process.md) — where testing fits
