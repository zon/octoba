# Input Specification

## Purpose

Print the workflow input for a workflow command. See [Commands Design](../docs/design/experience/commands.md#octoba-input) and [Work](work.md).

## Requirements

### Requirement: Input Command

`octoba input` SHALL read the workflow input at `/inputs/body.json` and write its content to standard output. It MUST NOT read the work ConfigMap or connect to NATS.

When `/inputs/body.json` does not exist, such as in a schedule step, it SHALL write nothing and exit 0.

It SHALL exit 0 when it writes the input. It SHALL exit 1 when it cannot read the input file or write standard output. The error SHALL name the failing input file or standard output.

#### Scenario: Workflow input is printed

- GIVEN a workflow input at `/inputs/body.json`
- WHEN the user runs `octoba input`
- THEN standard output holds the input content
- AND the command exits with code 0

#### Scenario: Missing input prints nothing

- GIVEN no file at `/inputs/body.json`
- WHEN the user runs `octoba input`
- THEN standard output is empty
- AND the command exits with code 0

#### Scenario: Input cannot be read

- GIVEN an input file the process cannot read
- WHEN the user runs `octoba input`
- THEN the command exits with code 1
- AND the error names the input file

#### Scenario: Standard output cannot be written

- GIVEN a workflow input
- WHEN the process cannot write to standard output
- THEN the command exits with code 1
- AND the error names standard output

#### Scenario: No work ConfigMap or NATS connection

- GIVEN no work ConfigMap and no reachable NATS server
- AND a workflow input at `/inputs/body.json`
- WHEN the user runs `octoba input`
- THEN standard output holds the input content
- AND the command does not connect to NATS
