# Webhooks Specification

## Purpose

Deploy the webhook gateway with the Helm chart and turn signed GitHub webhook requests into stream messages on the subjects from repository configs. See [Webhooks Design](../docs/design/experience/webhooks.md), [Webhooks Config Design](../docs/design/experience/webhooks-config.md), [Config Webhooks](config.md#requirement-webhooks), [OctobaConfig](octoba-config.md#requirement-webhook-routes), and [Helm Design](../docs/design/experience/helm.md#webhooks).

## Requirements

### Requirement: Gateway Deployment

The Helm chart SHALL deploy the webhook gateway when `webhooks.enabled` is true. It SHALL create the `webhooks` and `webhook-routes` ConfigMaps, Deployment, and Service in the Octoba namespace. It SHALL initialize `webhook-routes` with empty routes so the gateway starts before the first config. It SHALL use `image.repository` and `image.tag`.

The chart SHALL render `webhooks.tls.secret` and `webhooks.repos` into the `webhooks` ConfigMap under the `webhooks.yaml` key.

The Deployment SHALL run one replica with the `Recreate` strategy whose container runs `octoba gateway`. The Service SHALL expose port 443 to container port 8443.

The Deployment SHALL project the config ConfigMap and the controller-managed `webhook-routes` ConfigMap into `/etc/octoba` so the config is read at `/etc/octoba/webhooks.yaml` and the routes at `/etc/octoba/routes.yaml`. It SHALL mount the source NATS Secret at `/etc/octoba/nats`, the TLS Secret at `/etc/octoba/tls`, and each repo Secret at `/etc/octoba/repos/<secret>`. It SHALL render the NATS connection, stream, and payload limit from the chart values into the environment. It MUST NOT copy a secret value into the ConfigMap or environment.

The `webhooks` ConfigMap, Deployment, and Service SHALL carry `app.kubernetes.io/managed-by: Helm` and `app.kubernetes.io/component: webhooks`. The Deployment and Service SHALL select pods with `app.kubernetes.io/name: webhooks` in addition to those labels.

#### Scenario: Deploy creates the gateway resources

- GIVEN `webhooks.enabled: true` and a valid webhook config
- WHEN the chart installs
- THEN the Octoba namespace holds the `webhooks` and `webhook-routes` ConfigMaps, Deployment, and Service
- AND the `webhook-routes` ConfigMap holds empty routes
- AND the Deployment runs one replica of `octoba gateway`
- AND the config is stored under `webhooks.yaml`

#### Scenario: Gateway mounts its inputs

- GIVEN a repo Secret named `octoba-webhooks`
- AND a controller-managed `webhook-routes` ConfigMap
- WHEN the Deployment is read
- THEN the config is mounted at `/etc/octoba/webhooks.yaml`
- AND the routes are mounted at `/etc/octoba/routes.yaml`
- AND the NATS files are mounted at `/etc/octoba/nats`
- AND the TLS files are mounted at `/etc/octoba/tls`
- AND the repo Secret is mounted at `/etc/octoba/repos/octoba-webhooks`
- AND the environment holds the NATS URL, auth method, TLS setting, stream, and payload limit

#### Scenario: Service exposes TLS

- GIVEN a deployed gateway
- WHEN the Service is read
- THEN it exposes port 443 to container port 8443
- AND it selects pods labeled `app.kubernetes.io/name: webhooks`

#### Scenario: Deployment selector does not overlap the controller

- GIVEN a deployed controller and webhook gateway
- WHEN their Deployments are read
- THEN the webhook gateway pods carry `app.kubernetes.io/component: webhooks`
- AND the controller selector requires `app.kubernetes.io/component: common`

#### Scenario: Webhooks are disabled

- GIVEN `webhooks.enabled: false`
- WHEN the chart installs
- THEN the Octoba namespace holds no webhook gateway resources

### Requirement: TLS Secret Management

When cert-manager is used, the chart SHALL create a `Certificate` named by `webhooks.tls.secret` with `secretName` set to that name. The `Certificate` SHALL use `webhooks.tls.dnsNames` and `certManager.issuerRef`. cert-manager SHALL create and rotate the Secret.

`certManager.enabled` SHALL support `auto`, `true`, and `false`. `auto` SHALL create the `Certificate` when the `cert-manager.io/v1` API exists. `true` SHALL require cert-manager. `false` SHALL expect the Secret to exist.

The chart SHALL not create or change the TLS Secret. When cert-manager is not used, the Secret MUST exist and hold `tls.crt` and `tls.key`.

#### Scenario: cert-manager is available

- GIVEN `certManager.enabled: auto` and the `cert-manager.io/v1` API
- WHEN the chart installs with webhooks enabled
- THEN it creates a `Certificate` named by `webhooks.tls.secret`
- AND cert-manager writes the TLS Secret

#### Scenario: cert-manager is absent

- GIVEN `certManager.enabled: auto` and no cert-manager API
- WHEN the chart installs with webhooks enabled
- THEN it creates no `Certificate`
- AND it expects the TLS Secret to exist

#### Scenario: cert-manager is required

- GIVEN `certManager.enabled: true` and no cert-manager API
- WHEN the chart installs
- THEN the install fails naming cert-manager

#### Scenario: cert-manager is disabled

- GIVEN `certManager.enabled: false`
- WHEN the chart installs with webhooks enabled
- THEN it creates no `Certificate`
- AND the TLS Secret must already exist

### Requirement: Routes

The gateway SHALL read the routes at `/etc/octoba/routes.yaml`. A route SHALL hold the normalized repository URI and the webhook list for that repository.

The gateway SHALL select the route whose normalized repository URI matches the request repository. It SHALL ignore routes for a repository with no entry in the [webhooks config](webhooks-config.md#requirement-config-source). It SHALL reload the routes when the mounted file changes.

The [controller](octoba-config.md#requirement-webhook-routes) SHALL write the routes. It SHALL add the [webhook subjects](octoba-config.md#requirement-webhook-subjects) from repository configs.

#### Scenario: Route is selected by normalized URI

- GIVEN a repo entry in the webhooks config for `github.com/zon/octoba`
- AND a route for `github.com/zon/octoba` with one webhook
- WHEN a signed request has `repository.html_url` of `https://github.com/zon/octoba.git`
- THEN the gateway uses that route's webhooks

#### Scenario: Route without a repo config entry is ignored

- GIVEN a route for `github.com/zon/octoba`
- AND no repo entry for it in the webhooks config
- WHEN a request for that repository arrives
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Repository has no route

- GIVEN a repo entry in the webhooks config for `github.com/zon/octoba`
- AND no route for that repository
- WHEN a signed request for that repository arrives
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Routes are reloaded

- GIVEN a running gateway and a mounted routes file
- WHEN the mounted routes file changes
- THEN the gateway uses the new webhooks without a restart

#### Scenario: Controller registers subjects without a command

- GIVEN an installed chart with webhooks enabled
- AND an applied repository config with a webhook
- WHEN the user does not run any command
- THEN the controller adds the webhook subject to the stream
- AND it writes the route to the gateway

### Requirement: TLS

The gateway SHALL serve TLS 1.2 or later on port 8443. It SHALL read `tls.crt` and `tls.key` from `/etc/octoba/tls` and SHALL reload them when the mounted files change.

#### Scenario: TLS 1.2 is accepted and TLS 1.1 is rejected

- GIVEN a running gateway
- WHEN a client uses TLS 1.2
- THEN the connection succeeds
- AND a client using TLS 1.1 cannot complete the handshake

#### Scenario: Certificate is reloaded

- GIVEN a running gateway with a mounted certificate
- WHEN the mounted `tls.crt` and `tls.key` change
- THEN the gateway serves the new certificate without a restart

### Requirement: Gateway Runtime

`octoba gateway` SHALL read the config at `/etc/octoba/webhooks.yaml`, the routes at `/etc/octoba/routes.yaml`, the NATS files at `/etc/octoba/nats`, the TLS files at `/etc/octoba/tls`, and the repo Secrets at `/etc/octoba/repos/<secret>`. It SHALL read the NATS connection, stream, and payload limit from the environment. It SHALL reload the config, routes, and repo secrets when the mounted files change and SHALL serve until it receives a termination signal, then shut down.

#### Scenario: Gateway starts from its mounts

- GIVEN the mounted config, routes, NATS files, TLS files, repo Secrets, and NATS environment
- WHEN `octoba gateway` starts
- THEN it listens for HTTPS requests on port 8443

#### Scenario: Config and secrets are reloaded

- GIVEN a running gateway
- WHEN the mounted config or a repo Secret changes
- THEN the gateway uses the new repo list or secret without a restart

#### Scenario: Termination shuts down

- GIVEN a running gateway
- WHEN the process receives a termination signal
- THEN it stops accepting requests and exits

### Requirement: Request Handling

The gateway SHALL accept `POST` only and MUST return 405 for another method.

It MUST reject a body larger than `limits.natsPayload` with a 413 response before it parses the body. It MUST NOT publish the request. A body read failure SHALL return 500 and MUST NOT publish.

It SHALL read `repository.html_url` from the JSON body and normalize it by removing the scheme, removing a trailing slash, removing `.git`, and lowercasing it. It SHALL match the normalized value against each normalized repo `uri`. An invalid JSON body or invalid `repository.html_url` SHALL return 400, log the failure, and MUST NOT publish. A request with no matching repo SHALL return 202 and MUST NOT publish. Only the matched repo entry, its Secret, and the route with the same normalized URI SHALL apply.

#### Scenario: Non-POST request

- GIVEN a running gateway
- WHEN a client sends `GET`
- THEN the gateway returns 405
- AND it publishes nothing

#### Scenario: Body exceeds the payload limit

- GIVEN a body larger than `limits.natsPayload`
- WHEN the client sends it
- THEN the gateway returns 413
- AND it does not parse or publish the body

#### Scenario: Repo is matched after normalization

- GIVEN a repo URI of `github.com/zon/octoba`
- AND a payload with `repository.html_url` of `https://github.com/zon/octoba.git`
- WHEN the request arrives
- THEN the repo matches

#### Scenario: Unknown repo

- GIVEN a payload for a repository that is not configured
- WHEN the request arrives
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Invalid body

- GIVEN a body that is not JSON or has no valid `repository.html_url`
- WHEN the request arrives
- THEN the gateway returns 400
- AND it logs the failure
- AND it publishes nothing

#### Scenario: Body read fails

- GIVEN the gateway cannot read the request body
- WHEN the request arrives
- THEN the gateway returns 500
- AND it logs the failure
- AND it publishes nothing

### Requirement: Signature Verification

The gateway SHALL verify `X-Hub-Signature-256` with HMAC-SHA256 over the raw request body and the matched repo `secret`. It SHALL accept the `sha256=<hex>` form and compare signatures in constant time.

A missing or invalid signature SHALL return 401 and MUST NOT publish. The gateway SHALL reload repo Secrets when the mounted files change.

#### Scenario: Valid signature

- GIVEN a body and the matching HMAC-SHA256 signature
- WHEN the request arrives
- THEN the gateway verifies it and continues

#### Scenario: Invalid signature

- GIVEN a body and a signature for another body or secret
- WHEN the request arrives
- THEN the gateway returns 401
- AND it publishes nothing

#### Scenario: Missing signature

- GIVEN a request without `X-Hub-Signature-256`
- WHEN the request arrives
- THEN the gateway returns 401
- AND it publishes nothing

#### Scenario: Malformed signature

- GIVEN a signature without the `sha256=` prefix or with invalid hex
- WHEN the request arrives
- THEN the gateway returns 401
- AND it publishes nothing

#### Scenario: Repo Secret is reloaded

- GIVEN a running gateway
- WHEN the mounted repo Secret changes
- THEN a request signed with the new secret is accepted

### Requirement: Event Filtering

After it verifies the signature, the gateway SHALL select the route for the normalized repository URI and compare `X-GitHub-Event` with each webhook's `events` list. Event names SHALL match without case sensitivity. An empty list SHALL match every event.

A request without `X-GitHub-Event` SHALL return 202 and MUST NOT publish. A request for which no webhook matches the event SHALL return 202 and MUST NOT publish.

#### Scenario: Configured event is published

- GIVEN a webhook with the event `push`
- WHEN a request has `X-GitHub-Event: push`
- THEN the gateway publishes it

#### Scenario: Empty list matches every event

- GIVEN a webhook with an empty event list
- WHEN a request has any `X-GitHub-Event`
- THEN the gateway publishes it

#### Scenario: Filtered event

- GIVEN a webhook with the event `push`
- WHEN a request has `X-GitHub-Event: issues`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Missing event header

- GIVEN a request without `X-GitHub-Event`
- WHEN the request arrives
- THEN the gateway returns 202
- AND it publishes nothing

### Requirement: Payload Filters

The gateway SHALL apply each matching webhook's `filters` to the JSON body after it filters the event name and verifies the signature, and before it publishes. Every `require` entry SHALL match and every `reject` entry MUST NOT match. An omitted `filters` object or an empty list SHALL impose no condition.

A filter entry SHALL resolve `path` through JSON object keys separated by dots. A path through an array does not match. A property matches when it is a string equal to one of the entry's `values`. Comparison SHALL be exact and case-sensitive. A missing property or a property that is not a string SHALL NOT match.

Every webhook SHALL match on its own. A webhook whose filter fails SHALL publish nothing. A request with no matching webhook SHALL return 202 and MUST NOT publish. Filters apply to every event in the webhook's `events` list.

#### Scenario: Required property matches

- GIVEN a webhook that requires `ref` to be one of `refs/heads/main` and `refs/heads/release`
- WHEN a push body has `ref` `refs/heads/main`
- THEN the gateway publishes the event

#### Scenario: Required property does not match

- GIVEN a webhook that requires `ref` to be `refs/heads/main`
- WHEN a push body has `ref` `refs/heads/other`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Rejected property matches

- GIVEN a webhook that rejects `sender.login` `dependabot[bot]`
- WHEN a push body has `sender.login` `dependabot[bot]`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Rejected property does not match

- GIVEN a webhook that rejects `sender.login` `dependabot[bot]`
- WHEN a push body has `sender.login` `zon`
- THEN the gateway publishes the event

#### Scenario: Missing or non-string property

- GIVEN a webhook that requires `draft` to be the string `false`
- WHEN the body omits `draft` or has a boolean `draft`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Every required entry must match

- GIVEN a webhook that requires `ref` `refs/heads/main` and `action` `opened`
- WHEN a body matches only one requirement
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Comparison is case-sensitive

- GIVEN a webhook that requires `ref` `refs/heads/main`
- WHEN a push body has `ref` `refs/heads/Main`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Empty filters match every event

- GIVEN a webhook with an omitted `filters` object or empty lists
- WHEN any matching event arrives
- THEN the gateway applies no payload filter
- AND it publishes the event

#### Scenario: Filters apply to every event

- GIVEN a webhook with events `push` and `issues` that rejects `sender.login` `dependabot[bot]`
- WHEN an `issues` event has `sender.login` `dependabot[bot]`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Each webhook matches on its own

- GIVEN two webhooks for one repository
- AND the first requires `ref` `refs/heads/main`
- AND the second requires `ref` `refs/heads/release`
- WHEN a push body has `ref` `refs/heads/main`
- THEN the gateway publishes to the first webhook's subject
- AND it publishes nothing to the second webhook's subject

### Requirement: Publishing

The gateway SHALL publish the raw request body to the subject of every webhook whose event and filters match. It SHALL publish one message to every matching subject.

It SHALL copy only `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, `X-GitHub-Hook-Installation-Target-Type`, `Content-Type`, and `User-Agent` as NATS headers. It MUST drop every other header.

When `X-GitHub-Delivery` is present, the gateway SHALL set `Nats-Msg-Id` from `X-GitHub-Delivery` and the target subject. One delivery can publish to several subjects, and a redelivery within the stream duplicate window MUST NOT queue a second message for the same subject. A request without `X-GitHub-Delivery` SHALL publish without `Nats-Msg-Id`.

The gateway SHALL wait for the stream to store every message and then return 202. It SHALL return 503 when the stream does not store every message, including when the NATS connection is down. When `X-GitHub-Delivery` is present, a retry after a partial failure SHALL skip a subject that already has the message. See [Gateway Readiness](nats-connection.md#requirement-gateway-readiness).

#### Scenario: Payload is published

- GIVEN a signed push request for `github.com/zon/octoba`
- AND a matching webhook with subject `github.zon/octoba.push`
- WHEN the gateway publishes it
- THEN the stream holds the request body on `github.zon/octoba.push`
- AND the gateway returns 202

#### Scenario: Several webhooks publish to their subjects

- GIVEN two matching webhooks with subjects `github.zon/octoba.a` and `github.zon/octoba.b`
- WHEN a signed request arrives
- THEN the stream holds one message on each subject
- AND the gateway returns 202

#### Scenario: Headers are copied and dropped

- GIVEN a request with the GitHub headers, `Content-Type`, `User-Agent`, and `X-Other`
- WHEN the gateway publishes it
- THEN the message headers hold the listed GitHub headers, `Content-Type`, and `User-Agent`
- AND they do not hold `X-Other`

#### Scenario: Message ID suppresses a redelivery to the same subject

- GIVEN a request with `X-GitHub-Delivery: abc` and a matching webhook with subject `github.zon/octoba.push`
- WHEN the gateway publishes it
- THEN the message has a `Nats-Msg-Id`
- AND a second request with the same delivery ID for the same subject within the duplicate window stores one message

#### Scenario: One delivery to several subjects

- GIVEN a request with `X-GitHub-Delivery: abc` and two matching webhook subjects
- WHEN the gateway publishes it
- THEN the messages have different `Nats-Msg-Id` values

#### Scenario: Missing delivery header

- GIVEN a request without `X-GitHub-Delivery`
- WHEN the gateway publishes it
- THEN the message has no `Nats-Msg-Id`

#### Scenario: Stream does not store a message

- GIVEN a stream that rejects the publish or does not acknowledge it
- WHEN the request arrives
- THEN the gateway returns 503

#### Scenario: Retry skips a stored subject

- GIVEN a request with `X-GitHub-Delivery: abc` and two matching subjects
- AND the stream already holds the message for the first subject
- WHEN the gateway retries the request
- THEN it publishes only to the second subject
- AND it returns 202 after the stream stores it
