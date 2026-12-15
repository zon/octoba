# Publish Specification

## Purpose

Post a Workflow that publishes one message to a trigger subject. See [Commands Design](../docs/design/commands.md#octoba-publish-subject-file).

## Requirements

### Requirement: Publish Command

`octoba publish <subject> [<file>]` SHALL read `<file>`, or standard input when `<file>` is `-`. It SHALL use an empty payload when `<file>` is absent. It SHALL require `<subject>` to be a literal NATS subject with no wildcard and no empty token.

It SHALL read the `OctobaConfig` resources in the target namespace. The target namespace SHALL come from `--namespace`, or from the `namespace` in `.octoba/config.yaml` when `--namespace` is absent. It MUST match `<subject>` against the trigger subject patterns of those resources.

It SHALL fail before creating a Workflow when a matching trigger sets `input.schema`. It SHALL fail before creating a Workflow when a matching trigger requires an input and the payload is empty. An empty payload SHALL be allowed when no matching trigger requires an input. The error SHALL name the subject and the failing trigger, schema, input, file, or subject check.

It SHALL read the `cluster` ConfigMap named by the matching config's `spec.octobaNamespace` for the NATS connection, payload limit, and workflow TTL. It SHALL reject a payload larger than `limits.natsPayload` or the Kubernetes Secret size limit.

It SHALL post one Argo Workflow in the target namespace. The Workflow SHALL publish the payload to `<subject>` as a NATS message through the workflow output path. It SHALL store the payload in a Secret in the target namespace owned by the Workflow and mount it in the Workflow. It MUST NOT embed the payload in the Workflow spec. It SHALL use the `publishImage` from the matching `OctobaConfig`. When `publishImage` is absent, it SHALL use `ghcr.io/zon/octoba` tagged with the CLI version without its leading `v`. It MUST NOT use a trigger image or the config `image`. The Workflow SHALL carry the NATS connection environment and mount the `octoba-nats` Secret.

The command SHALL NOT connect to NATS. It SHALL exit 0 when it creates the Workflow. It SHALL exit 1 when a check fails, the config or payload cannot be read, no trigger matches, or the API rejects the Workflow.

#### Scenario: Message is published through a posted Workflow

- GIVEN a naming namespace with a trigger for `orders.created` and no input
- WHEN the user runs `octoba publish orders.created message.json --namespace orders`
- THEN one Workflow exists in `orders`
- AND the Workflow publishes the file content to `orders.created`
- AND the command exits with code 0

#### Scenario: Publish image selects the Workflow image

- GIVEN a matching config with `publishImage` `ghcr.io/zon/octoba:9.9.9`
- WHEN the user runs `octoba publish orders.created`
- THEN the posted Workflow uses `ghcr.io/zon/octoba:9.9.9`

#### Scenario: Missing publish image uses the plain Octoba image

- GIVEN a matching config without `publishImage` and a CLI version `v1.2.3-d42`
- WHEN the user runs `octoba publish orders.created`
- THEN the posted Workflow uses `ghcr.io/zon/octoba:1.2.3-d42`

#### Scenario: Standard input supplies the message

- GIVEN a trigger for `orders.created` and no input
- WHEN the user runs `jq -n '{id: 1}' | octoba publish orders.created - --namespace orders`
- THEN the Workflow publishes the standard input to `orders.created`
- AND the command exits with code 0

#### Scenario: Omitted file uses an empty payload

- GIVEN a trigger for `orders.created` and no input
- WHEN the user runs `octoba publish orders.created --namespace orders` without a file
- THEN the Workflow publishes an empty message to `orders.created`
- AND it does not read standard input
- AND the command exits with code 0

#### Scenario: Trigger input schema fails before the Workflow

- GIVEN a matching trigger with `input.schema: order`
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the subject, trigger, and schema
- AND it creates no Workflow

#### Scenario: Required input rejects an empty payload

- GIVEN a matching trigger with `input` and no schema
- WHEN the user runs `octoba publish` with an empty payload
- THEN the command exits with code 1
- AND the error names the subject and trigger
- AND it creates no Workflow

#### Scenario: Payload exceeds the limit

- GIVEN a payload larger than `limits.natsPayload`
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the payload limit
- AND it creates no Workflow

#### Scenario: Payload exceeds the Kubernetes Secret limit

- GIVEN a payload larger than the Kubernetes Secret size limit
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the payload limit
- AND it creates no Secret or Workflow

#### Scenario: Payload is carried in an owned Secret

- GIVEN a matching trigger and a payload
- WHEN the user runs `octoba publish`
- THEN the payload is in a Secret owned by the Workflow
- AND the Workflow mounts the Secret
- AND the Workflow spec does not hold the payload

#### Scenario: Unknown subject is rejected

- GIVEN no trigger in the namespace matches the subject
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the subject
- AND it creates no Workflow

#### Scenario: Wildcard subject is rejected

- GIVEN a subject with `*` or `>`
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the subject and literal check

#### Scenario: Namespace comes from the local config

- GIVEN `.octoba/config.yaml` sets `namespace: orders`
- WHEN the user runs `octoba publish orders.created` without `--namespace`
- THEN the command targets namespace `orders`

#### Scenario: No NATS connection from the command

- GIVEN no reachable NATS server
- WHEN the user runs `octoba publish`
- THEN the command posts the Workflow without connecting to NATS
