# Config Design

`.octoba/*.yaml` config schema. Most properties are optional.

```yaml
namespace: string       # required
octobaNamespace: string
image: <image>
workflows:
  <subject>: <workflow>
```

* `namespace` - Sets the namespace the workflows run in
* `octobaNamespace` - Where to find the cluster-wide Octoba namespace. The dispatcher lives here. Defaults to `octoba`. All config files must use the same value.
* `<image>` - Defines the default container [image](#image) used by each workflow
* `<workflows>` - Maps a primary NATS subject to a [workflow](#workflows)

## Image

An object configuring a container image.

```yaml
repository: string # required
tag: string
```

## Workflows

An object defining an Argo Workflow that a message triggers.

```yaml
name: string             # defaults to <file-name>-<subject>
subjects: [string]       # additional subjects
image: <image>           # overrides the default image
command: [string]        # workflow command, required
args: [string]           # workflow args
out: [string | <output>] # output subjects or objects
```

`name` is the workflow name. It defaults to the normalized `<file-name>-<subject>`. `<file-name>` is the config file name minus its extension. Octoba lowercases the name and replaces non-alphanumeric characters with `-`.

`subjects` lists additional NATS subjects that trigger the workflow. `octoba apply` adds the mapped subject to this list and removes repeats.

`octoba apply` errors if two workflows produce the same name.

### Input Mapping

Strings within workflow objects may contain input mapping, for example `{{subject}}`, `{{header}}`, or `{{body.order.total}}`. These values come from the NATS message. `{{body.*}}` reads the JSON body. `{{header.*}}` reads the NATS headers.

### Output

When workflows complete, they send UTF-8 JSON messages to the NATS subjects mapped to a file path. Each output gets three names from its subject:

* Environment variable: prefix `OUTPUT_`, replace non-alphanumeric characters with `_`, and uppercase the result
* File path: replace non-alphanumeric characters with `-`, lowercase the result, then prefix `/outputs/` and append `.json`
* Argo parameter: use the file stem

For example, `review.created` produces `OUTPUT_REVIEW_CREATED`, `/outputs/review-created.json`, and the parameter name `review-created`.

Output can be an object instead of a string. The object can override the env var or file path and provide a default value:

```yaml
subject: string # required
env: string
file: string
default: string
```

`octoba apply` errors if two outputs produce the same Argo parameter name, environment variable, or file path. It rejects an output subject equal to any subject that triggers the workflow.

`out` strings and the output object `subject` cannot use a mapped input value. `default` matches Argo Workflow parameter behavior. `octoba apply` validates all workflow output together. It errors if a single output is invalid.
