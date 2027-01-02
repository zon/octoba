# Cluster Config Specification

## Purpose
Cluster-wide Octoba settings, the Helm chart that installs the shared resources and the `OctobaConfig` CRD, and the bootstrap check. See [Cluster Config Design](../docs/design/experience/cluster-config.md) and [Helm Design](../docs/design/experience/helm.md).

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

The chart SHALL write `repoNamespaces`, `nats`, and `limits` into the `cluster` ConfigMap.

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
- AND the `cluster` ConfigMap holds both names

### Requirement: Shared Resources
The chart SHALL create these cluster-scoped resources:

* The `octobaconfigs.octoba.io` CustomResourceDefinition
* The `<release>-controller` ClusterRole
* The `controller-configs` ClusterRole and ClusterRoleBinding
* The workflow ClusterRole

It SHALL create these resources in the Octoba namespace:

* the `cluster` ConfigMap under the `cluster.yaml` key
* one controller Deployment, ServiceAccount, and RoleBinding

When `webhooks.enabled` is true, it SHALL create the `webhooks` ConfigMap, Deployment, and Service. When it uses cert-manager, it SHALL create the webhook `Certificate`.

For each `repoNamespaces` entry, the chart SHALL create:

* one controller RoleBinding
* one workflow RoleBinding
* one `octoba-nats` Secret copy

Chart resources SHALL carry `app.kubernetes.io/managed-by: Helm`. They SHALL NOT carry `app.kubernetes.io/part-of` or `app.kubernetes.io/instance`.

#### Scenario: Shared resources are created
- GIVEN a valid chart install
- WHEN the install completes
- THEN the `cluster` ConfigMap holds the cluster config
- AND the controller Deployment, ServiceAccount, and RoleBinding exist in the Octoba namespace
- AND the controller and workflow ClusterRoles exist
- AND the `OctobaConfig` CRD exists

#### Scenario: Per-namespace resources are created
- GIVEN `repoNamespaces: [shop]`
- WHEN the install completes
- THEN `shop` holds a controller RoleBinding, a workflow RoleBinding, and an `octoba-nats` Secret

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

### Requirement: CRD Installation
The chart SHALL install the `OctobaConfig` CRD from a template with `helm.sh/resource-policy: keep`. It MUST NOT use the `crds/` directory.

`helm upgrade` SHALL update the CRD schema. Removing the release SHALL keep the CRD and its resources.

The CRD SHALL be installed before the controller starts and before `octoba apply` writes a config. It SHALL hold the webhook, trigger, and schedule lists.

Schedules SHALL require an Argo Workflows installation with the `CronWorkflow` CRD.

#### Scenario: CRD is installed
- GIVEN a valid chart install
- WHEN the install completes
- THEN the API server serves `octobaconfigs.octoba.io/v1alpha1`

#### Scenario: Upgrade updates the schema
- GIVEN an installed chart and a changed CRD schema
- WHEN the user upgrades the chart
- THEN the API server serves the new schema

#### Scenario: CRD holds workflow and webhook sources

- GIVEN the installed CRD
- WHEN a config with a webhook, a trigger, and a schedule is applied
- THEN the API server accepts `spec.webhooks`, `spec.triggers`, and `spec.schedule`

#### Scenario: Schedule requires the CronWorkflow CRD

- GIVEN an Argo Workflows install without CronWorkflows
- WHEN the user applies a config with a schedule
- THEN the controller reports `Ready=False` with `reason: Invalid`

### Requirement: Controller Deployment
The chart SHALL create one controller Deployment in the Octoba namespace. It SHALL run one replica with the `Recreate` strategy.

The Deployment SHALL run `octoba controller` with the `image.repository` and `image.tag` values. It SHALL render the connection and limits into its environment and mount the source NATS Secret at `/etc/octoba/nats`.

#### Scenario: Controller Deployment is created
- GIVEN a valid chart install
- WHEN the install completes
- THEN one controller Deployment exists in the Octoba namespace
- AND it runs one replica with the `Recreate` strategy

#### Scenario: Deployment uses the image values
- GIVEN `image.repository: ghcr.io/zon/octoba` and `image.tag: 1.0.0`
- WHEN the install completes
- THEN the controller Deployment uses the image `ghcr.io/zon/octoba:1.0.0`

#### Scenario: Deployment holds the connection and limits
- GIVEN a valid chart install
- WHEN the Deployment environment is read
- THEN it holds the NATS URL, auth method, TLS setting, secret name, stream, and dispatch limits
- AND the source Secret is mounted at `/etc/octoba/nats`

### Requirement: Controller Permissions
The chart SHALL create the controller ServiceAccount, the `<release>-controller` ClusterRole, the `controller-configs` ClusterRole and ClusterRoleBinding, and a controller RoleBinding in the Octoba namespace. It SHALL create a controller RoleBinding in each `repoNamespaces` entry.

The controller SHALL be allowed to:

* get, list, and watch `OctobaConfig` in every namespace
* update `OctobaConfig` finalizers in every namespace
* update `OctobaConfig/status` in every namespace
* get the `cronworkflows.argoproj.io` CustomResourceDefinition
* create, get, update, and delete WorkflowTemplates, work ConfigMaps, CronWorkflows, and owned Secrets in repo namespaces
* create and get Workflows in repo namespaces
* get, create, update, and delete Leases in the Octoba namespace
* create, get, update, and delete the `webhook-routes` ConfigMap in the Octoba namespace
* read ConfigMaps and Secrets in the Octoba namespace and repo namespaces

#### Scenario: Controller identity and role are created
- GIVEN a valid chart install
- WHEN the install completes
- THEN the controller ServiceAccount, ClusterRole, and RoleBinding exist in the Octoba namespace

#### Scenario: Controller reads OctobaConfig resources
- GIVEN the installed controller ServiceAccount
- WHEN it lists and watches `OctobaConfig` resources in any namespace
- THEN the API server allows the request

#### Scenario: Controller updates status after a namespace leaves the list
- GIVEN a namespace that left `repoNamespaces`
- WHEN the controller sets `Ready=False` on its config
- THEN the API server allows the status update

#### Scenario: Controller creates Workflows
- GIVEN a `repoNamespaces` entry named `orders`
- WHEN the controller ServiceAccount creates and reads a Workflow in `orders`
- THEN the API server allows each request

#### Scenario: Controller manages CronWorkflows

- GIVEN a `repoNamespaces` entry named `orders`
- WHEN the controller ServiceAccount creates, updates, reads, lists, and deletes a CronWorkflow in `orders`
- THEN the API server allows each request

#### Scenario: Controller updates status
- GIVEN an `OctobaConfig` in `orders`
- WHEN the controller updates its status
- THEN the API server allows the request

#### Scenario: Controller manages webhook routes
- GIVEN a `repoNamespaces` entry named `orders`
- WHEN the controller ServiceAccount creates, reads, updates, and deletes the `webhook-routes` ConfigMap in the Octoba namespace
- THEN the API server allows each request

#### Scenario: Controller is not cluster-wide for workloads
- GIVEN a namespace outside `repoNamespaces`
- WHEN the controller ServiceAccount creates a Workflow there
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
The chart SHALL read the source Secret named by `nats.secret`, default `nats`, from the Octoba namespace. It SHALL copy its data into each `repoNamespaces` entry under the name `octoba-nats`.

It SHALL refresh the copy on install and upgrade. It MUST NOT remove the source Secret or the copies.

#### Scenario: Copy is created
- GIVEN a source Secret in the Octoba namespace
- WHEN the chart installs
- THEN each repo namespace holds an `octoba-nats` Secret with the same data

#### Scenario: Rotation is refreshed
- GIVEN a rotated source Secret
- WHEN the user upgrades the chart
- THEN each `octoba-nats` copy holds the new data

### Requirement: Bootstrap Check
`octoba bootstrap` SHALL check the NATS Secret and stream against the cluster config requirements. It SHALL change no Kubernetes resource.

It SHALL fail when:

* The Secret has keys for more than one auth method
* The server is older than 2.15.4
* The stream does not exist or does not use `limits` retention
* The stream limits do not cover `dispatchTimeout`

It SHALL accept `--namespace`, `--nats-url`, `--nats-secret`, `--nats-stream`, and `--dispatch-timeout`.

#### Scenario: Valid cluster passes
- GIVEN a valid Secret and stream
- WHEN the user runs `octoba bootstrap`
- THEN it exits 0

#### Scenario: Invalid cluster fails
- GIVEN a missing stream or an unsupported retention
- WHEN the user runs `octoba bootstrap`
- THEN it exits non-zero with an error naming the problem

#### Scenario: No image flags
- GIVEN a user running `octoba bootstrap`
- WHEN the command parses its options
- THEN image flags are rejected

### Requirement: Connection Settings
`url` SHALL hold one or more comma-separated NATS URLs. `secret` SHALL name the Secret holding credentials and TLS files. `auth` SHALL record the authentication method. `tls` SHALL record the TLS setting.

`octoba bootstrap` MAY override `url` with `--nats-url`. The controller SHALL read its connection from the environment the chart renders. [`octoba apply`](repository-apply.md#requirement-apply-command) and [`octoba delete`](repository-apply.md#requirement-delete-command) MUST NOT connect to NATS.

#### Scenario: Connection values are recorded
- GIVEN valid connection values
- WHEN the cluster config is read
- THEN it holds the URL, secret name, auth method, and TLS setting

#### Scenario: Command connection override
- GIVEN a cluster config URL that is only reachable inside the cluster
- WHEN the user runs `octoba bootstrap --nats-url nats://127.0.0.1:14222`
- THEN bootstrap connects to the forwarded URL

#### Scenario: Apply does not use NATS
- GIVEN a cluster config with a URL reachable only inside the cluster
- WHEN the user runs `octoba apply`
- THEN the command succeeds without connecting to NATS

#### Scenario: Auth methods from Secret keys
- GIVEN a Secret with the keys for one auth method
- WHEN the connection is built
- THEN it uses that method
- AND keys for more than one method are rejected

#### Scenario: TLS from ca.crt
- GIVEN a Secret with `ca.crt`
- WHEN `tls: true` is set
- THEN the client verifies the server with `ca.crt`
- AND an incomplete client certificate is rejected

### Requirement: NATS Stream
`stream` SHALL name the JetStream stream that carries application messages. The cluster administrator SHALL create it. The chart SHALL record it from `nats.stream`.

The [controller](octoba-config.md#requirement-stream-subjects) SHALL add missing trigger patterns, trigger output subjects, trigger dead-letter subjects, schedule output subjects, schedule dead-letter subjects, and the webhook subjects from repository configs. It MUST NOT remove a subject.

The controller SHALL hold a Kubernetes Lease named `octoba-stream-<hash>` in the Octoba namespace while it updates the stream. The hash SHALL use the stream name. The controller SHALL read the stream config under the lease, add its subjects, write the config, and release the lease.

The stream MUST use `limits` retention. Octoba SHALL use the stream creation time as the epoch.

#### Scenario: Missing stream
- GIVEN no stream named by `nats.stream`
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming the stream

#### Scenario: Unsupported retention
- GIVEN a stream without `limits` retention
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming the retention

#### Scenario: Old NATS server
- GIVEN a server older than 2.15.4
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming the server version

#### Scenario: max_age does not cover the dispatch timeout
- GIVEN `max_age` shorter than `limits.dispatchTimeout`
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming both values

#### Scenario: Duplicate window is too short
- GIVEN a `duplicate_window` shorter than `dispatchTimeout`
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming both values

#### Scenario: Duplicate window exceeds max_age
- GIVEN a `duplicate_window` longer than `max_age`
- WHEN the user runs `octoba bootstrap`
- THEN it fails naming both values

### Requirement: Dispatch Limits
`limits` SHALL hold `natsPayload`, `dispatchAttempts`, `dispatchTimeout`, and `workflowTTL`.

`natsPayload` SHALL be the maximum NATS message payload for input and output messages. It is required and MUST be a Kubernetes quantity.

`dispatchAttempts` SHALL default to 5. `dispatchTimeout` SHALL default to `1h` and MUST be less than the stream `max_age`. `workflowTTL` SHALL default to `168h`.

#### Scenario: Limit defaults
- GIVEN a cluster config without limits
- WHEN the chart renders the config
- THEN the defaults apply

#### Scenario: Invalid limit value
- GIVEN a limit that is not a valid quantity or duration
- WHEN the chart renders the config
- THEN it fails naming the value
