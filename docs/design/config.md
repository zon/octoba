# Config Design

`.octoba/*.yaml` config schema. Most properties are optional.

```yaml
image: <image>
triggers:
  <subject>: <event-source>
events:
  <subject>: <workflow>
```

* `<image>` defines the default container [image](#image) used by each workflow
* `<triggers>` maps NATS subjects to external [event sources](#event-sources)
* `<events>` maps NATS subjects to [workflows](#workflows)

## Image

An object configuring a container image.

```yaml
repository: string
tag: string
```

## Workflows

An object defining an Argo Workflow invoked following a message.

```yaml
image: <image>           # overrides the default image
command: [string]        # workflow command
args: [string]           # workflow args
out: [string | <output>] # output subjects or objects
```

### Input Mapping

Strings within workflow objects may contain input mapping. `{{subject}}`, `{{headers}}`, or `{{body.order.total}}` for example. These values come from the NATS message.

### Output

When workflows complete they send messages to NATS subjects mapped to a file path. The file path is calculated matching the subject. An environment variable is also created containing the output file path. A subject of `review.created` would result in an env var named `OUTPUT_REVIEW_CREATED` containing the path `/outputs/review-created.json`.

Workflows will fail if a declaired output is empty. A failed workflows sends none of it's output.

Output can be an object instead of a string. Output objects can override the env var or file path. Output objects can make output optional or provide a default value:

```yaml
subject: string
env: string
file: string
default: string
optional: bool
```

## Event Sources

Configures an external event source.

### GitHub

Creates a web hook event source that can be integrated with GitHub.

```yaml
github:
  repo: <repo-path>
  events: [<gh-event-type>]
```

Event types are appended to the trigger subject. A `push` event mapped to the trigger subect `repo` will send to the `repo.push` subject for example.