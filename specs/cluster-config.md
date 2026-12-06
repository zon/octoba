# Cluster Config Specification

## Purpose
Cluster-wide Octoba settings and the bootstrap command that creates them.

## Requirements

### Requirement: Bootstrap Command
`octoba bootstrap` SHALL create or update the shared Octoba resources in the Octoba namespace. The namespace SHALL default to `octoba` and MAY be set with `--namespace`.

It SHALL create the `cluster` ConfigMap with the cluster config under the `cluster.yaml` key. Shared resources SHALL carry `app.kubernetes.io/managed-by: Octoba` and `app.kubernetes.io/component: common`. They SHALL NOT carry `app.kubernetes.io/part-of` or `app.kubernetes.io/instance`.

When validation fails, the command SHALL exit non-zero with an error that names the failed setting. It SHALL NOT create or change any resource.

#### Scenario: Shared resources are created
- GIVEN a reachable Kubernetes cluster and NATS server
- WHEN the user runs `octoba bootstrap` with a valid NATS Secret, stream, and image
- THEN the `cluster` ConfigMap holds the cluster config
- AND the dispatcher Deployment, ServiceAccount, ClusterRole, and RoleBinding exist in the Octoba namespace
- AND the workflow ClusterRole exists

#### Scenario: Custom namespace
- GIVEN a reachable Kubernetes cluster and NATS server
- WHEN the user runs `octoba bootstrap --namespace flows`
- THEN every shared resource exists in the `flows` namespace

#### Scenario: Rerun updates shared resources
- GIVEN an existing bootstrap
- WHEN the user runs `octoba bootstrap` with different connection, limit, or image values
- THEN the shared resources hold the new values
- AND resources that Octoba does not manage are unchanged

#### Scenario: Validation failure leaves resources unchanged
- GIVEN an invalid NATS Secret, stream, or limit
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the failed setting
- AND it does not create or change any resource

### Requirement: Connection Settings
Bootstrap MUST require `--nats-url`. The Secret name SHALL default to `nats` and MAY be set with `--nats-secret`.

Bootstrap SHALL derive the auth method from the Secret keys. It SHALL enable TLS when the Secret has `ca.crt` and SHALL verify the server certificate with it.

#### Scenario: Connection values are recorded
- GIVEN a NATS Secret with a username and password
- WHEN the user runs `octoba bootstrap --nats-url nats://nats.octoba.svc:4222 --nats-stream orders`
- THEN the cluster config records the URL, the `nats` Secret name, the `basic` auth method, and TLS off

#### Scenario: Missing NATS URL
- GIVEN no `--nats-url` flag
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming `--nats-url`
- AND it does not create or change any resource

#### Scenario: Missing NATS Secret
- GIVEN a Secret name that does not exist in the Octoba namespace
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the Secret
- AND it does not create or change any resource

#### Scenario: Auth method from Secret keys
- GIVEN a NATS Secret with a `token` key
- WHEN the user runs `octoba bootstrap`
- THEN the cluster config records the `token` auth method

#### Scenario: Multiple auth methods
- GIVEN a NATS Secret with both `username` and `token` keys
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the conflicting auth methods

#### Scenario: Incomplete credentials
- GIVEN a NATS Secret with a `username` key and no `password` key
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the missing key

#### Scenario: TLS from ca.crt
- GIVEN a NATS Secret with `ca.crt`, `username`, and `password`
- WHEN the user runs `octoba bootstrap`
- THEN the cluster config records TLS on

#### Scenario: TLS off without ca.crt
- GIVEN a NATS Secret without `ca.crt`
- WHEN the user runs `octoba bootstrap`
- THEN the cluster config records TLS off

#### Scenario: Incomplete client certificate
- GIVEN a NATS Secret with `ca.crt` and `tls.crt` but no `tls.key`
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the missing key

### Requirement: NATS Stream
Bootstrap MUST require the stream from `--nats-stream` to exist. The flag SHALL default to `octoba`.

The stream MUST use `limits` retention, and the NATS server MUST be 2.10 or later.

#### Scenario: Stream name defaults
- GIVEN no `--nats-stream` flag
- WHEN the user runs `octoba bootstrap`
- THEN the cluster config records the `octoba` stream

#### Scenario: Missing stream
- GIVEN no stream with the requested name
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the stream
- AND it does not create or change any resource

#### Scenario: Unsupported retention
- GIVEN a stream with `interest` retention
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the retention setting

#### Scenario: Old NATS server
- GIVEN a NATS server older than 2.10
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming the server version

#### Scenario: Stream limits are met
- GIVEN a `limits` stream whose `max_age` exceeds the dispatch timeout and whose `duplicate_window` is at least the dispatch timeout and at most `max_age`
- WHEN the user runs `octoba bootstrap`
- THEN the command creates the shared resources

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
Bootstrap SHALL write the dispatch limits from the flags. `--dispatch-attempts` SHALL default to `5`, `--dispatch-timeout` to `1h`, and `--workflow-ttl` to `168h`.

`--nats-max-payload` SHALL default to the server `max_payload`. Bootstrap SHALL record the lower of the flag and the server value.

Values SHALL parse as a count, a Kubernetes quantity, or a duration according to their kind.

#### Scenario: Limit defaults
- GIVEN a server `max_payload` of 1 MiB and no limit flags
- WHEN the user runs `octoba bootstrap`
- THEN the cluster config records `dispatchAttempts: 5`, `dispatchTimeout: 1h`, `workflowTTL: 168h`, and `natsPayload` of 1 MiB

#### Scenario: Payload follows the server maximum
- GIVEN a server `max_payload` of 1 MiB
- WHEN the user runs `octoba bootstrap --nats-max-payload 2M`
- THEN the cluster config records a `natsPayload` of 1 MiB

#### Scenario: Payload below the server maximum
- GIVEN a server `max_payload` of 1 MiB
- WHEN the user runs `octoba bootstrap --nats-max-payload 512K`
- THEN the cluster config records a `natsPayload` of 512K

#### Scenario: Invalid limit value
- WHEN the user runs `octoba bootstrap` with an invalid quantity, duration, or attempt count
- THEN the command exits non-zero with an error naming the flag

### Requirement: Dispatcher Deployment
Bootstrap SHALL create or update one dispatcher Deployment in the Octoba namespace. It SHALL run one replica with the `Recreate` strategy.

The Deployment SHALL run the `octoba dispatcher` command with the image from `--image-repository` and `--image-tag`. It SHALL render the connection and limits into its environment.

Bootstrap SHALL reject a missing image repository or tag.

#### Scenario: Dispatcher Deployment is created
- GIVEN a valid bootstrap
- WHEN the command completes
- THEN one dispatcher Deployment exists in the Octoba namespace
- AND it runs one replica with the `Recreate` strategy

#### Scenario: Deployment uses the image flags
- GIVEN `--image-repository ghcr.io/zon/octoba` and `--image-tag 1.0.0`
- WHEN the user runs `octoba bootstrap`
- THEN the dispatcher Deployment uses the image `ghcr.io/zon/octoba:1.0.0`

#### Scenario: Missing image
- GIVEN no `--image-tag` flag
- WHEN the user runs `octoba bootstrap`
- THEN the command exits non-zero with an error naming `--image-tag`

#### Scenario: Deployment holds the connection and limits
- GIVEN a valid bootstrap
- WHEN the command completes
- THEN the dispatcher Deployment environment holds the NATS URL, auth method, TLS setting, secret name, stream, and dispatch limits

### Requirement: Dispatcher Permissions
Bootstrap SHALL create the dispatcher ServiceAccount, ClusterRole, and RoleBinding in the Octoba namespace.

The dispatcher SHALL be allowed to list and watch ConfigMaps in the Octoba namespace, create, read, update, and delete ConfigMaps there, and create and read Workflows in namespaces that bind the role.

#### Scenario: Dispatcher identity and role are created
- GIVEN a valid bootstrap
- WHEN the command completes
- THEN the dispatcher ServiceAccount, ClusterRole, and RoleBinding exist in the Octoba namespace

#### Scenario: Dispatcher reads dispatcher ConfigMaps
- GIVEN the bootstrapped dispatcher ServiceAccount
- WHEN it lists and watches ConfigMaps in the Octoba namespace
- THEN the API server allows the request

#### Scenario: Dispatcher manages state ConfigMaps
- GIVEN the bootstrapped dispatcher ServiceAccount
- WHEN it creates, reads, updates, and deletes a ConfigMap in the Octoba namespace
- THEN the API server allows each request

#### Scenario: Dispatcher creates Workflows
- GIVEN the bootstrapped dispatcher ServiceAccount
- AND a workflow namespace that binds the dispatcher ClusterRole
- WHEN it creates and reads a Workflow in that namespace
- THEN the API server allows each request

### Requirement: Workflow Permissions
Bootstrap SHALL create the workflow ClusterRole. It SHALL allow Argo's executor to create and patch `workflowtaskresults`.

[`octoba apply`](repository-apply.md#requirement-resource-set) SHALL bind the workflow ClusterRole to the default ServiceAccount in each workflow namespace.

#### Scenario: Workflow executor role is created
- GIVEN a valid bootstrap
- WHEN the command completes
- THEN the workflow ClusterRole exists
- AND it allows creating and patching `workflowtaskresults`
