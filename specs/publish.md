# Publish Specification

## Purpose

Check one output and write its output file before a workflow publishes it. See [Commands Design](../docs/design/commands.md#octoba-publish-subject-file), [Validate](validate.md), and [Schema Output Validation](schema.md#requirement-output-validation).

## Requirements

### Requirement: Publish Command

`octoba publish <subject> [<file>]` SHALL use the same subject, output, JSON, payload, and schema checks as [`octoba validate`](validate.md#requirement-validate-command). It SHALL read `<file>`, or standard input when `<file>` is absent or `-`.

When every check passes, it SHALL write the content to the file path of the named output in the work ConfigMap. It SHALL create or replace that file. It MUST NOT connect to NATS.

It SHALL exit 0 when it writes the file. It SHALL exit 1 when a check fails, the work ConfigMap or input cannot be read, the subject is not an output, or the file cannot be written. The error SHALL name the failing subject, file, output, schema, or check.

`octoba work` SHALL publish the written file after the command succeeds, like any other output. See [Output Publishing](work.md#requirement-output-publishing).

#### Scenario: File argument writes the output file

- GIVEN a checked output subject and a valid JSON file
- WHEN the user runs `octoba publish orders.done result.json`
- THEN the output file holds the file content
- AND the command exits with code 0

#### Scenario: Standard input writes the output file

- GIVEN a checked output subject and valid JSON on standard input
- WHEN the user runs `jq -n '{id: 1}' | octoba publish orders.done`
- THEN the output file holds the standard input
- AND the command exits with code 0

#### Scenario: Custom output file path

- GIVEN an output with `file: review.json`
- WHEN the user runs `octoba publish review.created review.json`
- THEN the command writes `review.json`

#### Scenario: Check failure writes nothing

- GIVEN a body that fails a subject, JSON, payload, or schema check
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND it writes no output file

#### Scenario: Unexpected subject is rejected

- GIVEN a subject that is not one of the workflow's outputs
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the subject

#### Scenario: File cannot be written

- GIVEN a valid body and an output path the process cannot write
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
- AND the error names the output file

#### Scenario: Work publishes the written file

- GIVEN a command that runs `octoba publish` and succeeds
- WHEN `octoba work` publishes the outputs
- THEN the stream holds the published file on its output subject

#### Scenario: No NATS connection

- GIVEN no reachable NATS server
- WHEN the user runs `octoba publish`
- THEN the command does not connect to NATS
- AND it still writes the output file

#### Scenario: Missing argument

- GIVEN a missing subject argument
- WHEN the user runs `octoba publish`
- THEN the command exits with code 1
