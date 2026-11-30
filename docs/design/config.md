# Config Design

`.octoba/*.yaml` config schema. Most properties are optional.

```yaml
image: <image>
triggers:
  <subject>: <event-source>
events:
  <subject>: <workflow>
```

* `<image>` defines the default container image used by each workflow
* `<triggers>` maps NATS subjects to external event sources
* `<events>` maps NATS subjects to workflows

## Image

An object configuring a container image.

```yaml
repository: string
tag: string
```

## Workflows

An object defining an Argo Workflow invoked following a message.

```yaml
image: <image>    # overrides the default image
command: [string] # workflow command
args: [string]    # workflow args
```

### Input Mapping

Strings within workflow objects may contain input mapping. `{{subject}}`, `{{headers}}`, or `{{body.order.total}}` for example. These values come from the NATS message.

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