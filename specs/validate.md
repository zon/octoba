# Validate Specification

## Purpose

Check one output before a workflow publishes it. See [Commands Design](../docs/design/experience/commands.md#octoba-validate-subject-file), [Schema Output Validation](schema.md#requirement-output-validation), and [Output](output.md).

## Requirements

### Requirement: Validate Command

`octoba validate <subject> [<file>]` SHALL read `<file>`, or standard input when `<file>` is absent or `-`. It MUST NOT connect to NATS and MUST NOT write an output file.

It SHALL read the work ConfigMap at `/etc/octoba/work.yaml`. It SHALL require `<subject>` to name one of the workflow's outputs. Any other subject SHALL be an error.

It SHALL require `<subject>` to be a literal NATS subject with no wildcard and no empty token. It SHALL require the content to be UTF-8 JSON. When `NATS_MAX_PAYLOAD` is set, it SHALL require the content to fit that payload limit. When the named output sets `fanout`, it SHALL require the content to be a JSON array and each item to fit the limit. When the named output sets a schema, it SHALL require the content to match that [schema](schema.md#requirement-output-validation).

It SHALL exit 0 when every check passes. It SHALL exit 1 when a check fails, the work ConfigMap or file cannot be read, the subject is not an output, or `<subject>` is missing. The error SHALL name the failing subject, file, output, schema, or check.

The work step provides the environment, including the payload limit from the cluster config.

#### Scenario: Valid file

- GIVEN a file holding JSON and an output subject
- WHEN the user runs `octoba validate orders.created order.json`
- THEN the command exits with code 0

#### Scenario: Valid standard input

- GIVEN JSON on standard input and an output subject
- WHEN the user runs `octoba validate orders.created -`
- THEN the command exits with code 0

#### Scenario: Absent file reads standard input

- GIVEN JSON on standard input and an output subject
- WHEN the user runs `octoba validate orders.created`
- THEN the command reads standard input
- AND it exits with code 0

#### Scenario: Subject must name an output

- GIVEN an output subject in the work ConfigMap
- WHEN the user runs `octoba validate` with that subject
- THEN the command accepts the subject

#### Scenario: Unexpected subject

- GIVEN a literal subject that is not one of the workflow's outputs
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the subject

#### Scenario: Work ConfigMap is missing

- GIVEN no work ConfigMap at `/etc/octoba/work.yaml`
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the ConfigMap

#### Scenario: Invalid JSON

- GIVEN a file that does not hold JSON
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the file and the JSON check

#### Scenario: Wildcard subject

- GIVEN a subject with `*` or `>`
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the subject

#### Scenario: Empty subject token

- GIVEN a subject with an empty token
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the subject

#### Scenario: Payload exceeds the limit

- GIVEN a payload larger than `NATS_MAX_PAYLOAD`
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the payload limit

#### Scenario: No limit is set

- GIVEN no `NATS_MAX_PAYLOAD` in the environment
- AND any valid JSON payload
- WHEN the user runs `octoba validate`
- THEN the command applies the output, subject, JSON, and schema checks
- AND it applies no payload limit

#### Scenario: Fanout content must be an array

- GIVEN a fanout output
- AND content that is not a JSON array
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the array check

#### Scenario: Fanout array uses the item limit

- GIVEN a fanout output
- AND a JSON array whose items fit `NATS_MAX_PAYLOAD` but whose total size exceeds it
- WHEN the user runs `octoba validate`
- THEN the command exits with code 0

#### Scenario: Schema mismatch

- GIVEN an output with a schema
- AND a body that does not match it
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the workflow, output subject, schema, and failing path

#### Scenario: File cannot be read

- GIVEN a file that does not exist
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the file

#### Scenario: No output file is written

- GIVEN valid standard input for an output
- AND an absent output file
- WHEN the user runs `octoba validate`
- THEN the command writes no output file

#### Scenario: Missing argument

- GIVEN a missing subject argument
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
