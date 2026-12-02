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
* `octobaNamespace` - Where to find the cluster wide Octoba namespace. Argo Events resources live here. Defaults to `octoba`. All config files must use the same value.
* `<image>` - Defines the default container [image](#image) used by each workflow
* `<workflows>` - Maps a primary NATS subject to a [workflow](#workflows)

## Image

An object configuring a container image.

```yaml
repository: string # required
tag: string
```

## Workflows

An object defining an Argo Workflow invoked following a message.

```yaml
name: string             # defaults to <file-name>-<subject>
subjects: [string]       # additional subjects
image: <image>           # overrides the default image
command: [string]        # workflow command, required
args: [string]           # workflow args
out: [string | <output>] # output subjects or objects
```

`name` is the workflow name. It defaults to the normalized `<file-name>-<subject>`. `<file-name>` is the config file name minus its extension. Names are lowercased with non-alphanumeric characters replaced by `-`.

`subjects` lists additional NATS subjects that trigger the workflow. `octoba apply` adds the mapped subject to this list and removes repeats.

`octoba apply` errors if two workflows produce the same name.

### Input Mapping

Strings within workflow objects may contain input mapping. `{{subject}}`, `{{header}}`, or `{{body.order.total}}` for example. These values come from the NATS message. `{{body.*}}` reads the JSON body. `{{header.*}}` reads the NATS headers.

### Output

When workflows complete they send UTF-8 JSON messages to NATS subjects mapped to a file path. The file path is calculated matching the subject. An environment variable is also created containing the output file path. A subject of `review.created` would result in an env var named `OUTPUT_REVIEW_CREATED` containing the path `/outputs/review-created.json`. Output env vars replace non-alpha-numeric values with `_` and upper case letters. File paths replace non-alpha-numeric values with `-` and lower case letters. Each output also has an Argo parameter name. It is the file stem, using the same lower-case `-` rule.

Output can be an object instead of a string. Output objects can override the env var or file path. Output objects can provide a default value:

```yaml
subject: string # required
env: string
file: string
default: string
```

`octoba apply` errors if two outputs produce the same Argo parameter name, environment variable, or file path. It rejects an output subject equal to any subject that triggers the workflow.

`out` strings and output object `subjects` can not be set with a mapped input value. `default` matches Argo Workflow parameter behavior. All workflow output is validated together. No messages are sent if a single output is invalid.
