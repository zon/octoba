# Cluster Config Specification

## Purpose
Cluster-wide Octoba settings, the Helm chart that installs the shared resources, and the bootstrap check. See [Cluster Config Design](../docs/design/cluster-config.md) and [Helm Design](../docs/design/helm.md).

## Requirements

### Requirement: Helm Chart Inputs
The Octoba Helm chart SHALL install the shared Octoba resources. It SHALL accept these values:

* `repoNamespaces` — the existing namespaces that hold workflows
* `nats.url`, `nats.secret`, `nats.auth`, `nats.tls`, `nats.stream`
* `limits.natsPayload`, `limits.dispatchAttempts`, `limits.dispatchTimeout`, `limits.workflowTTL`
* `image.repository`, `image.tag`
* `certManager.enabled`, `certManager.issuerRef`
* `webhooks.enabled`, `webhooks.tls.secret`, `webhooks.tls.dnsNames`, `webhooks.repos`

It MUST require `nats.url`, `nats.stream`, `limits.natsPayload`, `image.repository`, and `image.tag`. It SHALL default `nats.secret` to `nats`, `limits.dispatchAttempts` to `5`, `limits.dispatchTimeout` to `1h`, `limits.workflowTTL` to `168h`, and `certManager.enabled` to `auto`.

The chart's release namespace SHALL be the Octoba namespace. The chart SHALL NOT create a namespace. It MUST fail when the release namespace or a `repoNamespaces` entry does not exist.

#### Scenario: Chart installs into an existing namespace
- GIVEN an existing Octoba namespace, NATS Secret, and stream
- WHEN the user installs the chart with valid values
- THEN the chart succeeds
- AND it creates the shared resources

#### Scenario: Missing namespace
- GIVEN no namespace named by the release or `repoNamespaces`
- WHEN the user installs the chart
- THEN the install fails
- AND the chart creates no resource in the missing namespace

#### Scenario: Several repo namespaces
- GIVEN `repoNamespaces: [shop, billing]`
- WHEN the user installs the chart
- THEN the chart creates the per-namespace resources in `shop` and `billing`

### Requirement: Shared Resources
The chart SHALL create these resources in the Octoba namespace:

* the `cluster` ConfigMap under the `cluster.yaml` key
* one dispatcher Deployment, ServiceAccount, and RoleBinding
* the dispatcher and workflow ClusterRoles

When `webhooks.enabled` is true, it SHALL create the `webhooks` ConfigMap, Deployment, and Service. When it uses cert-manager, it SHALL create the webhook `Certificate`.

For each `repoNamespaces` entry, the chart SHALL create:

* one dispatcher RoleBinding
* one workflow RoleBinding
* one `octoba-nats` Secret copy

Chart resources SHALL carry `app.kubernetes.io/managed-by: Helm`. They SHALL NOT carry `app.kubernetes.io/part-of` or `app.kubernetes.io/instance`.

#### Scenario: Shared resources are created
- GIVEN a valid chart install
- WHEN the install completes
- THEN the `cluster` ConfigMap holds the cluster config
- AND the dispatcher Deployment, ServiceAccount, and RoleBinding exist in the Octoba namespace
- AND the dispatcher and workflow ClusterRoles exist

#### Scenario: Per-namespace resources are created
- GIVEN `repoNamespaces: [shop]`
- WHEN the install completes
- THEN `shop` holds a dispatcher RoleBinding, a workflow RoleBinding, and an `octoba-nats` Secret

#### Scenario: Rerun updates shared resources
- GIVEN an installed chart
- WHEN the user upgrades it with different connection, limit, or image values
- THEN the shared resources hold the new values
- AND resources outside the chart are unchanged

#### Scenario: Webhook resources are optional
- GIVEN `webhooks.enabled: false`
- WHEN the install completes
- THEN the Octoba namespace holds no webhook gateway resources
- AND `webhooks.enabled: true` creates the `webhooks` ConfigMap, Deployment, and Service

### Requirement: Dispatcher Deployment
The chart SHALL create one dispatcher Deployment in the Octoba namespace. It SHALL run one replica with the `Recreate` strategy.

The Deployment SHALL run `octoba dispatcher` with the `image.repository` and `image.tag` values. It SHALL render the connection and limits into its environment and mount the source NATS Secret at `/etc/octoba/nats`.

#### Scenario: Dispatcher Deployment is created
- GIVEN a valid chart install
- WHEN the install completes
- THEN one dispatcher Deployment exists in the Octoba namespace
- AND it runs one replica with the `Recreate` strategy

#### Scenario: Deployment uses the image values
- GIVEN `image.repository: ghcr.io/zon/octoba` and `image.tag: 1.0.0`
- WHEN the install completes
- THEN the dispatcher Deployment uses the image `ghcr.io/zon/octoba:1.0.0`

#### Scenario: Deployment holds the connection and limits
- GIVEN a valid chart install
- WHEN the Deployment environment is read
- THEN it holds the NATS URL, auth method, TLS setting, secret name, stream, and dispatch limits
- AND the source Secret is mounted at `/etc/octoba/nats`

### Requirement: Dispatcher Permissions
The chart SHALL create the dispatcher ServiceAccount, ClusterRole, and RoleBinding in the Octoba namespace. It SHALL create a dispatcher RoleBinding in each `repoNamespaces` entry.

The dispatcher SHALL be allowed to list and watch ConfigMaps in the Octoba namespace, create, read, update, and delete ConfigMaps there, and create and read Workflows in the repo namespaces.

#### Scenario: Dispatcher identity and role are created
- GIVEN a valid chart install
- WHEN the install completes
- THEN the dispatcher ServiceAccount, ClusterRole, and RoleBinding exist in the Octoba namespace

#### Scenario: Dispatcher reads dispatcher ConfigMaps
- GIVEN the installed dispatcher ServiceAccount
- WHEN it lists and watches ConfigMaps in the Octoba namespace
- THEN the API server allows the request

#### Scenario: Dispatcher creates Workflows
- GIVEN a `repoNamespaces` entry named `orders`
- WHEN the dispatcher ServiceAccount creates and reads a Workflow in `orders`
- THEN the API server allows each request

#### Scenario: Dispatcher is not cluster-wide
- GIVEN a namespace outside `repoNamespaces`
- WHEN the dispatcher ServiceAccount creates a Workflow there
- THEN the API server rejects the request

### Requirement: Workflow Permissions
The chart SHALL create the workflow ClusterRole. It SHALL allow Argo's executor to create and patch `workflowtaskresults`. It SHALL bind the ClusterRole to the `default` ServiceAccount in each `repoNamespaces` entry.

#### Scenario: Workflow executor role is created
- GIVEN a valid chart install
- WHEN the install completes
- THEN the workflow ClusterRole exists
- AND it allows creating and patching `workflowtaskresults`

#### Scenario: Workflow executor is bound per namespace
- GIVEN `repoNamespaces: [orders]`
- WHEN the install completes
- THEN `orders` holds a RoleBinding that binds `default` to the workflow ClusterRole

### Requirement: Secret Copies
The chart SHALL copy the source NATS Secret into each `repoNamespaces` entry under the name `octoba-nats`. One copy SHALL serve every repository and config in the namespace.

The chart SHALL refresh the copies on install and upgrade. It SHALL NOT change the source Secret or the repo Secrets.

#### Scenario: Copy is created
- GIVEN a source Secret named `nats`
- WHEN the install completes
- THEN each repo namespace holds an `octoba-nats` Secret
- AND its keys and values match the source

#### Scenario: Source name is configurable
- GIVEN `nats.secret: cluster-nats`
- WHEN the install completes
- THEN the chart copies `cluster-nats`
- AND the copy is still named `octoba-nats`

#### Scenario: Rotation is refreshed
- GIVEN an installed chart
- WHEN the source Secret changes and the user upgrades the chart
- THEN every `octoba-nats` copy holds the new values

### Requirement: Bootstrap Check
`octoba bootstrap` SHALL validate the NATS Secret and stream against the cluster config requirements. It SHALL NOT create or change a Kubernetes resource.

It SHALL accept `--namespace | -n`, `--nats-url`, `--nats-secret`, `--nats-stream`, and `--dispatch-timeout`. It MUST require `--nats-url`. `--namespace` SHALL default to `octoba`, `--nats-secret` to `nats`, `--nats-stream` to `octoba`, and `--dispatch-timeout` to `1h`.

When validation fails, the command SHALL exit non-zero with an error naming the failed setting.

#### Scenario: Valid cluster passes
- GIVEN a valid NATS Secret and stream
- WHEN the user runs `octoba bootstrap`
- THEN the command exits successfully
- AND it changes no resource

#### Scenario: Invalid cluster fails
- GIVEN a NATS Secret with keys for more than one auth method
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the auth methods
- AND it changes no resource

#### Scenario: No image flags
- GIVEN a valid cluster
- WHEN the user runs `octoba bootstrap` with `--image-repository` or `--image-tag`
- THEN the command rejects the flag

### Requirement: Connection Settings
The chart SHALL record `nats.url`, `nats.secret`, `nats.auth`, `nats.tls`, and `nats.stream` in the `cluster` ConfigMap. `nats.auth` SHALL name the authentication method the Secret supports. `nats.tls` SHALL be true when the Secret has `ca.crt`.

`octoba bootstrap` SHALL reject a Secret with keys for more than one auth method, incomplete credentials, or an incomplete client certificate.

`octoba apply`, `octoba delete`, and `octoba webhooks` SHALL accept `--nats-url` to override the recorded URL for the command's own connection. They MUST NOT use the override for the resources they write.

#### Scenario: Connection values are recorded
- GIVEN a NATS Secret with a username and password
- WHEN the chart installs
- THEN the cluster config records the URL, `nats` Secret name, `basic` auth method, and TLS off

#### Scenario: Command connection override
- GIVEN a cluster config URL that is only reachable inside the cluster
- WHEN the user runs a command with `--nats-url nats://127.0.0.1:14222`
- THEN the command connects to `nats://127.0.0.1:14222`
- AND a resource it writes keeps the cluster config URL

#### Scenario: Auth methods from Secret keys
- GIVEN a NATS Secret with a `token` key
- WHEN the user installs the chart with `nats.auth: token`
- THEN the cluster config records `token`

#### Scenario: Multiple auth methods
- GIVEN a NATS Secret with both `username` and `token` keys
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the conflicting methods

#### Scenario: TLS from ca.crt
- GIVEN a NATS Secret with `ca.crt`, `username`, and `password`
- WHEN the user installs the chart with `nats.tls: true`
- THEN the cluster config records TLS on

#### Scenario: Incomplete client certificate
- GIVEN a NATS Secret with `ca.crt` and `tls.crt` but no `tls.key`
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the missing key

### Requirement: NATS Stream
The chart SHALL record `nats.stream`. The stream MUST exist, MUST use `limits` retention, and the NATS server MUST be 2.10 or later. `max_age` MUST exceed the dispatch timeout. `duplicate_window` MUST be at least the dispatch timeout and MUST NOT exceed `max_age`.

`octoba bootstrap` SHALL check these requirements.

#### Scenario: Missing stream
- GIVEN no stream with the requested name
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the stream

#### Scenario: Unsupported retention
- GIVEN a stream with `interest` retention
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the retention setting

#### Scenario: Old NATS server
- GIVEN a NATS server older than 2.10
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the server version

#### Scenario: max_age does not cover the dispatch timeout
- GIVEN a stream whose `max_age` is not longer than the dispatch timeout
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming `max_age` and the dispatch timeout

#### Scenario: Duplicate window is too short
- GIVEN a stream whose `duplicate_window` is shorter than the dispatch timeout
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming `duplicate_window`

#### Scenario: Duplicate window exceeds max_age
- GIVEN a stream whose `duplicate_window` is longer than `max_age`
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming `duplicate_window` and `max_age`

### Requirement: Dispatch Limits
The chart SHALL record `limits.natsPayload`, `limits.dispatchAttempts`, `limits.dispatchTimeout`, and `limits.workflowTTL`. `limits.natsPayload` MUST be a Kubernetes quantity. The durations MUST parse as durations and `limits.dispatchAttempts` MUST be a positive count.

#### Scenario: Limit defaults
- WHEN the user installs the chart without the optional limit values
- THEN the cluster config records `dispatchAttempts: 5`, `dispatchTimeout: 1h`, and `workflowTTL: 168h`

#### Scenario: Invalid limit value
- WHEN the user installs the chart with an invalid quantity, duration, or attempt count
- THEN the install fails with an error naming the value
