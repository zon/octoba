# Webhooks Specification

## Purpose

Deploy the webhook gateway with the Helm chart and turn signed GitHub webhook requests into stream messages. See [Webhooks Design](../docs/design/webhooks.md), [Webhooks Config Design](../docs/design/webhooks-config.md), [Helm Design](../docs/design/helm.md#webhooks), and [Commands Design](../docs/design/commands.md#octoba-webhooks).

## Requirements

### Requirement: Gateway Deployment

The Helm chart SHALL deploy the webhook gateway when `webhooks.enabled` is true. It SHALL create the `webhooks` ConfigMap, Deployment, and Service in the Octoba namespace. It SHALL use `image.repository` and `image.tag`.

The chart SHALL render `webhooks.tls.secret` and `webhooks.repos` into the ConfigMap under the `webhooks.yaml` key.

The Deployment SHALL run one replica with the `Recreate` strategy whose container runs `octoba gateway`. The Service SHALL expose port 443 to container port 8443.

The Deployment SHALL mount the config ConfigMap at `/etc/octoba` so the config is read at `/etc/octoba/webhooks.yaml`, the source NATS Secret at `/etc/octoba/nats`, the TLS Secret at `/etc/octoba/tls`, and each repo Secret at `/etc/octoba/repos/<secret>`. It SHALL render the NATS connection, stream, and payload limit from the chart values into the environment. It MUST NOT copy a secret value into the ConfigMap or environment.

The ConfigMap, Deployment, and Service SHALL carry `app.kubernetes.io/managed-by: Helm` and `app.kubernetes.io/component: webhooks`. The Deployment and Service SHALL select pods with `app.kubernetes.io/name: webhooks` in addition to those labels.

#### Scenario: Deploy creates the gateway resources

- GIVEN `webhooks.enabled: true` and a valid webhook config
- WHEN the chart installs
- THEN the Octoba namespace holds the `webhooks` ConfigMap, Deployment, and Service
- AND the Deployment runs one replica of `octoba gateway`
- AND the config is stored under `webhooks.yaml`

#### Scenario: Gateway mounts its inputs

- GIVEN a repo Secret named `octoba-webhooks`
- WHEN the Deployment is read
- THEN the config is mounted at `/etc/octoba/webhooks.yaml`
- AND the NATS files are mounted at `/etc/octoba/nats`
- AND the TLS files are mounted at `/etc/octoba/tls`
- AND the repo Secret is mounted at `/etc/octoba/repos/octoba-webhooks`
- AND the environment holds the NATS URL, auth method, TLS setting, stream, and payload limit

#### Scenario: Service exposes TLS

- GIVEN a deployed gateway
- WHEN the Service is read
- THEN it exposes port 443 to container port 8443
- AND it selects pods labeled `app.kubernetes.io/name: webhooks`

#### Scenario: Deployment selector does not overlap the dispatcher

- GIVEN a deployed dispatcher and webhook gateway
- WHEN their Deployments are read
- THEN the webhook gateway pods carry `app.kubernetes.io/component: webhooks`
- AND the dispatcher selector requires `app.kubernetes.io/component: common`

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

### Requirement: Subject Command

`octoba webhooks` SHALL read the `webhooks` ConfigMap from `--namespace`, validate the referenced Secrets, and add every derived webhook subject to the stream. It SHALL NOT create or change a Kubernetes resource.

`--namespace | -n` SHALL default to `octoba`. `--nats-url` SHALL override the cluster config URL for the command's own connection. The command MUST NOT accept a config file or image flags.

The command SHALL validate a TLS Secret holding `tls.crt` and `tls.key` and each repo Secret holding the `secret` key. A missing Secret or key MUST stop the command before it changes the stream.

The command SHALL hold the [stream update lease](cluster-config.md#requirement-nats-stream) while it updates the stream. When the stream rejects a subject, the command MUST fail.

#### Scenario: Subjects are added

- GIVEN a repo URI of `github.com/zon/octoba` with the event `push`
- WHEN the user runs `octoba webhooks`
- THEN the stream holds `github.zon/octoba.push`
- AND the command changes no Kubernetes resource

#### Scenario: Missing Secret

- GIVEN a config whose TLS Secret or repo Secret is missing
- WHEN the user runs `octoba webhooks`
- THEN the command fails with an error naming the Secret
- AND it changes no resource

#### Scenario: Missing Secret key

- GIVEN a TLS Secret without `tls.crt` or a repo Secret without `secret`
- WHEN the user runs `octoba webhooks`
- THEN the command fails with an error naming the Secret and key

#### Scenario: Stream rejects a subject

- GIVEN a webhook subject that the stream rejects
- WHEN the user runs `octoba webhooks`
- THEN the command fails naming the subject
- AND it changes no resource

#### Scenario: Removed arguments

- GIVEN the command
- WHEN the user passes a config file or an image flag
- THEN the command rejects it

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

`octoba gateway` SHALL read the config at `/etc/octoba/webhooks.yaml`, the NATS files at `/etc/octoba/nats`, the TLS files at `/etc/octoba/tls`, and the repo Secrets at `/etc/octoba/repos/<secret>`. It SHALL read the NATS connection, stream, and payload limit from the environment. It SHALL reload the config and repo secrets when the mounted files change and SHALL serve until it receives a termination signal, then shut down.

#### Scenario: Gateway starts from its mounts

- GIVEN the mounted config, NATS files, TLS files, repo Secrets, and NATS environment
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

It MUST reject a body larger than `limits.natsPayload` with a 413 response before it parses the body. It MUST NOT publish the request.

It SHALL read `repository.html_url` from the JSON body and normalize it by removing the scheme, removing a trailing slash, removing `.git`, and lowercasing it. It SHALL match the normalized value against each normalized repo `uri`. A request with no repository, an invalid body, or no matching repo SHALL return 202 and MUST NOT publish. Only the matched repo entry and its Secret SHALL apply.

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

#### Scenario: Body has no repository

- GIVEN a body that is not JSON or has no `repository.html_url`
- WHEN the request arrives
- THEN the gateway returns 202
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

The gateway SHALL compare `X-GitHub-Event` with the matched repo `events` list after it verifies the signature. Event names SHALL match without case sensitivity. An empty list SHALL match every event.

A request without `X-GitHub-Event` or with an event not in the list SHALL return 202 and MUST NOT publish.

#### Scenario: Configured event is published

- GIVEN a repo with the event `push`
- WHEN a request has `X-GitHub-Event: push`
- THEN the gateway publishes it

#### Scenario: Empty list matches every event

- GIVEN a repo with an empty event list
- WHEN a request has any `X-GitHub-Event`
- THEN the gateway publishes it

#### Scenario: Filtered event

- GIVEN a repo with the event `push`
- WHEN a request has `X-GitHub-Event: issues`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Missing event header

- GIVEN a request without `X-GitHub-Event`
- WHEN the request arrives
- THEN the gateway returns 202
- AND it publishes nothing

### Requirement: Payload Filters

The gateway SHALL apply the matched repo `filters` to the JSON body after it filters the event name and verifies the signature, and before it publishes. Every `require` entry SHALL match and every `reject` entry MUST NOT match. An omitted `filters` object or an empty list SHALL impose no condition.

A filter entry SHALL resolve `path` through JSON object keys separated by dots. A path through an array does not match. A property matches when it is a string equal to one of the entry's `values`. Comparison SHALL be exact and case-sensitive. A missing property or a property that is not a string SHALL NOT match.

A request that fails a filter SHALL return 202 and MUST NOT publish. Filters apply to every event in the repo `events` list.

#### Scenario: Required property matches

- GIVEN a repo that requires `ref` to be one of `refs/heads/main` and `refs/heads/release`
- WHEN a push body has `ref` `refs/heads/main`
- THEN the gateway publishes the event

#### Scenario: Required property does not match

- GIVEN a repo that requires `ref` to be `refs/heads/main`
- WHEN a push body has `ref` `refs/heads/other`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Rejected property matches

- GIVEN a repo that rejects `sender.login` `dependabot[bot]`
- WHEN a push body has `sender.login` `dependabot[bot]`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Rejected property does not match

- GIVEN a repo that rejects `sender.login` `dependabot[bot]`
- WHEN a push body has `sender.login` `zon`
- THEN the gateway publishes the event

#### Scenario: Missing or non-string property

- GIVEN a repo that requires `draft` to be the string `false`
- WHEN the body omits `draft` or has a boolean `draft`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Every required entry must match

- GIVEN a repo that requires `ref` `refs/heads/main` and `action` `opened`
- WHEN a body matches only one requirement
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Comparison is case-sensitive

- GIVEN a repo that requires `ref` `refs/heads/main`
- WHEN a push body has `ref` `refs/heads/Main`
- THEN the gateway returns 202
- AND it publishes nothing

#### Scenario: Empty filters match every event

- GIVEN a repo with an omitted `filters` object or empty lists
- WHEN any matching event arrives
- THEN the gateway applies no payload filter
- AND it publishes the event

#### Scenario: Filters apply to every event

- GIVEN a repo with events `push` and `issues` that rejects `sender.login` `dependabot[bot]`
- WHEN an `issues` event has `sender.login` `dependabot[bot]`
- THEN the gateway returns 202
- AND it publishes nothing

### Requirement: Publishing

The gateway SHALL publish the raw request body to `github.<path>.<event>`, where `<path>` is the normalized repo URI without its host and `<event>` is the lowercased `X-GitHub-Event` value.

It SHALL copy only `X-GitHub-Event`, `X-GitHub-Delivery`, `X-GitHub-Hook-ID`, `X-GitHub-Hook-Installation-Target-ID`, `X-GitHub-Hook-Installation-Target-Type`, `Content-Type`, and `User-Agent` as NATS headers. It MUST drop every other header. It SHALL set `Nats-Msg-Id` from `X-GitHub-Delivery` when the header is present. A request without it SHALL publish without `Nats-Msg-Id`.

The gateway SHALL wait for the stream to store the message and return 202. It SHALL return 503 when the stream does not store the message.

#### Scenario: Payload is published

- GIVEN a signed push request for `github.com/zon/octoba`
- WHEN the gateway publishes it
- THEN the stream holds the request body on `github.zon/octoba.push`
- AND the gateway returns 202

#### Scenario: Headers are copied and dropped

- GIVEN a request with the GitHub headers, `Content-Type`, `User-Agent`, and `X-Other`
- WHEN the gateway publishes it
- THEN the message headers hold the listed GitHub headers, `Content-Type`, and `User-Agent`
- AND they do not hold `X-Other`

#### Scenario: Message ID suppresses a redelivery

- GIVEN a request with `X-GitHub-Delivery: abc`
- WHEN the gateway publishes it
- THEN the message has `Nats-Msg-Id: abc`
- AND a second request with the same delivery ID within the duplicate window stores one message

#### Scenario: Missing delivery header

- GIVEN a request without `X-GitHub-Delivery`
- WHEN the gateway publishes it
- THEN the message has no `Nats-Msg-Id`

#### Scenario: Stream does not store the message

- GIVEN a stream that rejects the publish or does not acknowledge it
- WHEN the request arrives
- THEN the gateway returns 503
