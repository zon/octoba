# Schema Design

How Octoba validates workflow input and output with JSON Schema.

## Named Schemas

[`.octoba/config.yaml`](config.md#schemas) holds a `schemas` map. Each key names one JSON Schema document, inline or from a file.

A document must be a JSON object. It uses [JSON Schema](https://json-schema.org/) draft 2020-12. A `$ref` must resolve inside its own document. Octoba does not fetch a remote schema or another file.

[`octoba apply`](commands.md#octoba-apply) reads each schema file and compiles every document. An invalid document fails the apply. It stores the documents in the [`OctobaConfig`](octoba-config.md). A schema file change takes effect on the next apply.

The work step reads the documents from the work ConfigMap, so it never reads a schema file. The [controller](controller.md) compiles the documents again before it renders a workflow.

## References

A workflow [input](config.md#input) and an [output](config.md#output) may name a schema. The name must exist in `schemas`. A missing name is an error.

A workflow uses only the schemas it names. The controller writes those documents into the work ConfigMap. An unused schema stays out of it.

## Input

A trigger may set `input.schema`. [`octoba work`](work.md#input) validates the source body against that schema after it fetches the message and before it writes `/inputs/body.json`. It validates the body, not the headers or the subject.

A bad body is an input failure. `octoba work` exits with code 3 and publishes a header-only work dead letter when the workflow has one. A retry cannot fix the message, so Argo does not retry the step. See [Dead Letter](dead-letter.md#work).

A schedule has no source message. It must not set `input`.

## Output

An output may set `schema`. Octoba validates a body against that schema before it publishes to the output subject. The check applies to the output file and the output default. [`octoba validate`](commands.md#octoba-validate-subject-file) and [`octoba publish`](commands.md#octoba-publish-subject-file) run the same check. A bad body fails the step or command. Octoba validates the body, not the headers.

A [fanout](config.md#output) output holds a JSON array. Its schema validates the array and must allow arrays. `octoba apply` and the controller reject a schema whose declared type conflicts with an array.

## Errors

A schema error names the workflow, the input or output subject, and the schema name. It includes the failing value or path.
