# Config Design

`.octoba/*.yaml` repository config schema. Most properties are optional.

```yaml
namespace: string       # required
octobaNamespace: string
image: <image>
deadLetter: <subject | <dead-letter>> # default for every workflow
secrets: [<secret>]      # mounts on every workflow
repos:
- uri: string                  # required
  dir: string                  # default: base name of uri
  workingDir: bool             # default: false
  githubInstallationId: string # optional, HTTPS only
workflows:
  <subject-pattern>: <workflow>
```

* `namespace` — Sets the namespace the workflows run in. It must be in the [Helm chart](helm.md)'s `repoNamespaces`
* `octobaNamespace` — Where to find the cluster-wide Octoba namespace. The dispatcher lives here. It is the chart's release namespace. Defaults to `octoba`. All config files must use the same value.
* `<image>` — Defines the default container [image](#image) for each workflow
* `deadLetter` — Default settings for messages a workflow cannot process. See [Dead Letter](dead-letter.md)
* `secrets` — Mounts Secrets on every workflow. A workflow can add or override a mount. See [Secrets](#secrets)
* `<repos>` — Lists Git repositories the work step clones before it runs the workflow command. See [Repos](#repos)
* `<workflows>` — Maps a NATS subject pattern to a [workflow](#workflows)

## Image

An object configuring a container image.

```yaml
repository: string # required
tag: string
```

See [Work Image](release.md#work-image) for the image convention and build steps.

## Dead Letter

`deadLetter` sets where Octoba publishes a message that a workflow cannot process. The top-level value is the default for every workflow. A workflow can override it or set `null` to disable it. The `attempts` value sets work step attempts. Dispatch attempts come from the [cluster config](cluster-config.md#limits). See [Dead Letter](dead-letter.md).

## Repos

`repos` lists Git repositories that [`octoba work`](commands.md#octoba-work) clones before it runs the workflow command. Every workflow in the config file uses the same list.

```yaml
repos:
- uri: github.com/zon/octoba
  dir: octoba
  workingDir: true
- uri: https://github.com/zon/other
  githubInstallationId: "7890"
```

`uri` is the repository host and path. A bare host and path or a `git@<host>:<path>` value uses SSH. An `https://` value uses HTTPS. Octoba rejects `http://`. See [Git Auth](git-auth.md) for the transports.

`githubInstallationId` pins the GitHub App installation for an HTTPS repo. It must hold a positive integer. Setting it on an SSH repo fails validation. Without it, the work step resolves the installation from the repository. See [Git Auth](git-auth.md#installation).

The repository goes into the work directory under its base name. The base name is the last part of the `uri` path without `.git`. For `github.com/zon/octoba`, the default `dir` is `octoba`.

`dir` overrides the directory name. It is relative to the work directory and must be one path segment. It cannot be empty, `.`, or `..`. Two repositories in one config file must not use the same directory.

`workingDir` makes the repository directory the working directory for the workflow command. It defaults to `false`. At most one repository in a config file may set it to `true`. A config file with more than one fails validation.

Each repo namespace with a config that lists `repos` must hold the `octoba-git` Secret. The Secret holds credentials for every transport the config uses. One Secret serves every repository and config in the namespace.

SSH needs `ssh-privatekey` and may use `ssh-knownhosts`. HTTPS needs `github-app-id` and `github-app-private-key`. An HTTPS repo gives the workflow command an authenticated `gh` for that installation. See [Git Auth](git-auth.md#commands).

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: octoba-git
  namespace: shop
type: Opaque
stringData:
  ssh-privatekey: |
    -----BEGIN OPENSSH PRIVATE KEY-----
    ...
  ssh-knownhosts: | # optional
    github.com ssh-ed25519 AAAA...
  github-app-id: "123456"
  github-app-private-key: |
    -----BEGIN RSA PRIVATE KEY-----
    ...
```

An SSH-only Secret may use type `kubernetes.io/ssh-auth`.

[`octoba apply`](commands.md#octoba-apply) checks the Secret has the keys the config needs. When a key is missing, apply requires its option: `--git-private-key`, `--git-known-hosts`, `--github-app-id`, or `--github-app-private-key`. It fills only absent keys and never changes a key that exists. See [Git Auth](git-auth.md#credentials) and [Work](work.md#repositories) for how the work step uses the credentials.

## Secrets

`secrets` lists Kubernetes Secrets to mount in the work container. The top-level list mounts on every workflow in the file. A workflow `secrets` list adds mounts for that workflow. When a workflow entry has the same `name` as a top-level entry, it replaces that entry. A list cannot name the same Secret twice.

An entry configures one mount:

```yaml
name: string     # required
destFile: string # mount one key at this file
destDir: string  # mount every key at this directory
```

`name` is the Secret name. The Secret must exist in the workflow namespace. [`octoba apply`](commands.md#octoba-apply) checks it before it makes any change.

`destFile` mounts one key as a file. The file base name names the Secret key, so `destFile: /run/secrets/token` mounts key `token`. `octoba apply` checks the key exists.

`destDir` mounts every key in the Secret at the directory.

Set only one of `destFile` and `destDir`. Without either, the Secret mounts at `/etc/octoba/secrets/<name>`. A relative destination resolves under `/workspace`. An absolute destination is used as written. Destinations must be distinct and must not replace the built-in mounts at `/etc/octoba/work.yaml`, `/etc/octoba/nats`, `/etc/octoba/git`, `/inputs`, `/outputs`, or `/workspace`. A destination cannot mount at or inside a configured [repo](#repos) directory, because the clone needs an empty directory. The mount is read-only.

```yaml
secrets:
- name: shared
  destDir: /etc/octoba/secrets/shared

workflows:
  orders.created:
    command: [./run.sh]
    secrets:
    - name: orders-token
      destFile: /run/secrets/orders-token
```

`octoba apply` mounts the effective list. The work ConfigMap does not hold Secret data. See [Work](work.md#step).

## Workflows

An object defining an Argo Workflow that a message triggers.

```yaml
name: string             # defaults to <file-name>-<subject-pattern>
subjects: [string]       # additional subject patterns
image: <image>           # overrides the default image
deadLetter: <subject | <dead-letter> | null> # overrides the default
secrets: [<secret>]      # adds to or overrides the top-level mounts
ttl: string              # overrides the cluster workflow TTL
mutex: string            # serializes workflows that share this name
command: [string]        # workflow command, required
args: [string]           # workflow args
out: [string | <output>] # output subjects or objects
```

`name` is the workflow name. Octoba normalizes it to a DNS label. It lowercases the name, replaces non-alphanumeric characters with `-`, and trims leading and trailing `-`. An explicit name must be at most 63 characters after normalization.

The default is the normalized `<file-name>-<subject-pattern>`. `<file-name>` is the config file name minus its extension. When the default exceeds 63 characters, Octoba truncates the normalized name to leave room for a short hash and appends a hash of the raw `<file-name>:<subject-pattern>`.

`ttl` sets how long Octoba keeps a finished Workflow. It uses a duration, for example `72h`. It defaults to `limits.workflowTTL` in the [cluster config](cluster-config.md#limits). See [Argo Workflows](argo.md#workflows).

`mutex` serializes Workflows that use the same value in the same namespace. Argo runs one of them at a time and queues the rest in creation order. It must be a DNS label and cannot use input mapping. Without it, the Workflow has no mutex.

`subjects` lists additional subject patterns that trigger the workflow. `octoba apply` adds the mapped subject pattern to this list and removes repeats.

A subject pattern may use `*` to match one token or `>` to match the rest.

`octoba apply` errors if two workflows produce the same name. That includes two short defaults that collide. Set an explicit `name` on one workflow.

Octoba records an activation sequence for each subject pattern when it first applies the pattern. A pattern that keeps its value keeps its sequence. A new or changed pattern starts at the next stream sequence. See [Consumers](consumers.md#start-position) for how a message matches a pattern.

### Input Mapping

The workflow `command`, `args`, and output `default` may contain input mapping, for example `{{subject}}`, `{{header.x}}`, or `{{body.order.total}}`. These values come from the NATS message. `{{body.*}}` reads the JSON body. `{{header.*}}` reads the NATS headers.

`octoba work` resolves the mapping at runtime. The `name`, `subjects`, `image`, `deadLetter`, `secrets`, and `repos` fields cannot use input mapping.

### Output

When workflows complete, they publish UTF-8 JSON messages to the NATS subjects mapped to a file path. Each output gets two names from its subject:

* Environment variable: prefix `OUTPUT_`, replace non-alphanumeric characters with `_`, and uppercase the result
* File path: replace non-alphanumeric characters with `-`, lowercase the result, then prefix `/outputs/` and append `.json`

For example, `review.created` produces `OUTPUT_REVIEW_CREATED` and `/outputs/review-created.json`.

The environment variable holds the file path. `octoba work` sets it for the workflow command. The command writes the output to that path.

Output can be an object instead of a string. The object can override the environment variable or file path and provide a default value:

```yaml
subject: string # required
env: string
file: string
default: string
```

`octoba apply` errors if two outputs produce the same environment variable or file path. It rejects an output subject that matches any subject pattern that triggers the workflow.

`out` strings and the output object `subject`, `env`, and `file` cannot use a mapped input value. `default` may. See [Work](work.md#output) for default handling. `octoba apply` validates all workflow output together. It errors if a single output is invalid.
