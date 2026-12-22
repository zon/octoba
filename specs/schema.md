# Schema Specification

## Purpose

Validate workflow input and output bodies against named JSON Schema documents. See [Schema Design](../docs/design/experience/schema.md#named-schemas).

## Requirements

### Requirement: Schema Documents

A schema document SHALL be a JSON object. A schema file SHALL hold the document in JSON or YAML. Octoba SHALL interpret the document as [JSON Schema](https://json-schema.org/) draft 2020-12.

A `$ref` MUST resolve inside its own document. Octoba MUST NOT fetch a remote schema or read another file for a reference.

`octoba apply` and the controller SHALL compile every document. A document that is not a JSON object or does not compile SHALL be an error naming the schema name and the failing value or path.

#### Scenario: Inline document compiles

- GIVEN a config with an inline schema object
- WHEN the config is loaded
- THEN the document compiles

#### Scenario: JSON schema file compiles

- GIVEN a schema file holding a JSON object
- WHEN `octoba apply` reads it
- THEN the document compiles

#### Scenario: YAML schema file compiles

- GIVEN a schema file holding the document in YAML
- WHEN `octoba apply` reads it
- THEN the document compiles

#### Scenario: Local reference compiles

- GIVEN a document whose `$ref` points inside the same document
- WHEN the document is compiled
- THEN the reference resolves

#### Scenario: Remote reference is rejected

- GIVEN a document whose `$ref` points to a remote schema or another file
- WHEN the document is compiled
- THEN the command reports an error naming the schema and the reference

#### Scenario: Invalid document is rejected

- GIVEN a schema entry that is not a JSON object, or a document that does not compile
- WHEN `octoba apply` reads the config
- THEN the command reports an error naming the schema and the failing value or path
- AND it writes no `OctobaConfig`

### Requirement: Schema References

A trigger input and an output MAY name a schema from the config `schemas` map. See [Config Schemas](config.md#requirement-schemas).

A named schema MUST exist. A missing name SHALL be an error. A workflow SHALL use only the schemas it names. An unused schema MAY stay in the config.

A trigger `input.schema` MUST NOT use input mapping. An output `schema` MUST NOT use input mapping. A schedule MUST NOT set `input`.

#### Scenario: Trigger input names a schema

- GIVEN a trigger with `input.schema: order`
- AND a schema named `order`
- WHEN the config is validated
- THEN the trigger input uses the `order` schema

#### Scenario: Output names a schema

- GIVEN an output with `schema: invoice`
- AND a schema named `invoice`
- WHEN the config is validated
- THEN the output uses the `invoice` schema

#### Scenario: Missing schema name

- GIVEN a trigger input or output that names a schema not in `schemas`
- WHEN the config is validated
- THEN the command reports an error naming the workflow and schema

#### Scenario: Schedule input is rejected

- GIVEN a schedule that sets `input`
- WHEN the config is validated
- THEN the command reports an error naming the schedule and `input`

#### Scenario: Unused schema is accepted

- GIVEN a schema that no workflow names
- WHEN the config is validated
- THEN the config is accepted

### Requirement: Input Validation

In trigger mode, when the workflow names an input schema, `octoba work` SHALL validate the fetched source body against it after it fetches the message and before it writes `/inputs/body.json` or runs the command. It SHALL validate the body only, not the headers or the subject.

A body that does not match SHALL be an input failure. `octoba work` SHALL NOT write the input files or run the command. It SHALL publish a header-only work dead letter when the workflow has one and exit with code 3, so Argo does not retry the step. See [Work Dead Letter](work.md#requirement-work-dead-letter).

A trigger without an input schema SHALL skip the check. A schedule MUST NOT check an input schema.

#### Scenario: Valid body passes

- GIVEN a trigger input schema that requires `id`
- AND a source body with `id`
- WHEN `octoba work` fetches the message
- THEN the schema check passes
- AND it writes `/inputs/body.json`

#### Scenario: Invalid body is an input failure

- GIVEN a trigger input schema that requires `id`
- AND a source body without `id`
- WHEN `octoba work` fetches the message
- THEN it does not write the input files
- AND it does not run the command
- AND it exits with code 3

#### Scenario: Headers and subject are not checked

- GIVEN a trigger input schema
- AND a source message whose headers and subject do not match the schema shape
- WHEN `octoba work` validates the body
- THEN the headers and subject are not checked

#### Scenario: No input schema skips the check

- GIVEN a trigger without an input schema
- AND any JSON source body
- WHEN `octoba work` fetches the message
- THEN it does not run a schema check

#### Scenario: Schedule has no input schema

- GIVEN a schedule
- WHEN `octoba work` runs
- THEN it does not run an input schema check

### Requirement: Output Validation

When an output names a schema, `octoba work` SHALL validate the body against it before it publishes. The body SHALL come from the output file or from the output default. It SHALL validate the body only, not the headers.

A body that does not match SHALL fail the step with code 1 and publish nothing for that output. The check SHALL apply to trigger and schedule outputs.

A fanout output body SHALL be a JSON array. Its schema SHALL validate the array and allow arrays. A schema type that conflicts with an array SHALL fail config validation.

[`octoba validate`](validate.md#requirement-validate-command) and [`octoba output`](output.md#requirement-output-command) SHALL run the same schema check before they succeed.

#### Scenario: Output file matches

- GIVEN an output with a schema
- AND an output file that matches it
- WHEN `octoba work` publishes the output
- THEN the output is published

#### Scenario: Output default matches

- GIVEN an output with a schema and a default that matches it
- AND no output file
- WHEN `octoba work` publishes the output
- THEN the default is published

#### Scenario: Output mismatch fails the step

- GIVEN an output with a schema
- AND an output file that does not match it
- WHEN `octoba work` publishes the output
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Fanout output schema matches an array

- GIVEN a fanout output with an array schema
- AND an output file holding a JSON array that matches it
- WHEN `octoba work` publishes the output
- THEN it publishes each array item

#### Scenario: Fanout output schema mismatch

- GIVEN a fanout output with an array schema
- AND an output file holding a JSON array that does not match it
- WHEN `octoba work` publishes the output
- THEN the step fails with code 1
- AND no item is published

#### Scenario: Fanout output conflicting schema

- GIVEN a fanout output with a schema whose type is `object`
- WHEN `octoba apply` validates the config
- THEN the config fails validation

#### Scenario: Output schema applies to a schedule

- GIVEN a schedule output with a schema
- AND a body that does not match it
- WHEN `octoba work` publishes the output
- THEN the step fails with code 1
- AND the output is not published

#### Scenario: Validate and output use the same check

- GIVEN an output with a schema
- AND a body that does not match it
- WHEN the user runs `octoba validate` or `octoba output`
- THEN both commands fail with the same schema check

### Requirement: Schema Distribution

`octoba apply` SHALL store loaded schema documents in the `OctobaConfig`. A schema file path MUST NOT reach the resource.

The controller SHALL write only the schema documents named by a workflow's input and outputs into that workflow's work ConfigMap. An unused schema SHALL stay out.

`octoba work`, `octoba validate`, and `octoba output` SHALL read the documents from the work ConfigMap. They MUST NOT read a schema file.

A schema file change SHALL take effect on the next `octoba apply`. The controller SHALL compile the stored documents again before it renders a workflow.

#### Scenario: Documents are stored

- GIVEN a config with a schema file
- WHEN `octoba apply` converts the config
- THEN the `OctobaConfig` holds the document
- AND it holds no file path

#### Scenario: Only named schemas are mounted

- GIVEN a workflow that names one of two schemas
- WHEN the controller renders its work ConfigMap
- THEN the ConfigMap holds the named document
- AND it does not hold the unused document

#### Scenario: Runtime reads the ConfigMap

- GIVEN a work ConfigMap with a schema document
- WHEN `octoba work` or `octoba validate` checks a body
- THEN it reads the document from the work ConfigMap
- AND it reads no schema file

#### Scenario: File change waits for apply

- GIVEN a schema file that changes after an apply
- WHEN the controller renders a workflow before the next apply
- THEN it uses the document stored in the `OctobaConfig`

### Requirement: Schema Errors

A schema error SHALL name the workflow, the input or output subject, the schema name, and the failing value or path.

#### Scenario: Input error names the context

- GIVEN a bad source body for a trigger with an input schema
- WHEN the schema check fails
- THEN the error names the trigger, the source subject, the schema, and the failing path

#### Scenario: Output error names the context

- GIVEN a bad output body for an output with a schema
- WHEN the schema check fails
- THEN the error names the workflow, the output subject, the schema, and the failing path
