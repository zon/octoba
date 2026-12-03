# Validate Specification

## Purpose

Check an output subject and payload before publishing. See [Commands Design](../docs/design/commands.md#octoba-validate-subject-file).

## Requirements

### Requirement: Validate Command

`octoba validate <subject> <file>` SHALL read `<file>`, or standard input when `<file>` is `-`. It MUST NOT connect to NATS.

It SHALL require `<subject>` to be a literal NATS subject with no wildcard and no empty token. It SHALL require the content to be UTF-8 JSON. When `NATS_MAX_PAYLOAD` is set, it SHALL require the content to fit that payload limit.

It SHALL exit with code 0 when every check passes. It SHALL exit with code 1 when a check fails, the file cannot be read, or an argument is missing. The error SHALL name the failing subject, file, or check.

#### Scenario: Valid file

- GIVEN a file holding JSON and a literal subject
- WHEN the user runs `octoba validate orders.created order.json`
- THEN the command exits with code 0

#### Scenario: Valid standard input

- GIVEN JSON on standard input and a literal subject
- WHEN the user runs `octoba validate orders.created -`
- THEN the command exits with code 0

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
- THEN the command checks only the subject and JSON

#### Scenario: File cannot be read

- GIVEN a file that does not exist
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
- AND the error names the file

#### Scenario: Missing argument

- GIVEN a missing subject or file argument
- WHEN the user runs `octoba validate`
- THEN the command exits with code 1
