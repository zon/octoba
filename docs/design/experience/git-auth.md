# Git Auth Design

How [`octoba work`](commands.md#octoba-work) authenticates repository clones. See [Repos](config.md#repos) for the config fields.

## Transport

Each repo uses SSH or HTTPS. The `uri` scheme selects the transport:

* `github.com/zon/octoba` and `git@github.com:zon/octoba` — SSH
* `ssh://github.com/zon/octoba` — SSH
* `https://github.com/zon/octoba` — HTTPS

Octoba rejects `http://` and any other scheme. A repository config may mix SSH and HTTPS repos.

The work step clones an HTTPS repo at its `https://` URI. It clones an SSH repo as `git@<host>:<path>`.

An HTTPS host must be a GitHub host. `github.com` uses `https://api.github.com`. A GitHub Enterprise Server host uses `https://<host>/api/v3`.

## Credentials

The `octoba-git` Secret in the repo namespace holds credentials for both transports. One Secret serves every repository and config in the namespace.

| Key | Use |
|-----|-----|
| `ssh-privatekey` | SSH private key |
| `ssh-knownhosts` | Optional SSH known hosts |
| `github-app-id` | GitHub App ID |
| `github-app-private-key` | GitHub App PEM private key |

Octoba requires `ssh-privatekey` when a config has an SSH repo. It requires `github-app-id` and `github-app-private-key` when a config has an HTTPS repo. The GitHub App credentials authenticate the HTTPS clones and the `gh` and Git operations in the workflow command. See [Commands](#commands).

An SSH-only Secret may use type `kubernetes.io/ssh-auth`. A Secret with GitHub App keys uses type `Opaque`.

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

[`octoba apply`](commands.md#octoba-apply) checks for the keys the config needs before it writes the `OctobaConfig`. It fills only absent keys and never overwrites a key that exists. It takes the values from these options:

* `--git-private-key` — `ssh-privatekey`
* `--git-known-hosts` — `ssh-knownhosts`
* `--github-app-id` — `github-app-id`
* `--github-app-private-key` — `github-app-private-key`

A missing key without its option fails `octoba apply`. The [controller](controller.md) rechecks the Secret and reports a missing key as `Ready=False` with `MissingSecret`. `octoba delete` does not remove the Secret.

## Installation

An HTTPS repo may set `githubInstallationId` in the [repository config](config.md#repos). The work step uses that value when the config sets it. Without it, the work step resolves the installation with `GET /repos/<owner>/<repo>/installation`.

The field is a pin, not a credential. It stays in the repository config and the rendered work ConfigMap. The Secret does not hold it. `octoba apply` does not call the GitHub API.

A reinstall creates a new installation ID. Update the config and re-run `octoba apply` when a repo pins the old value.

## Work

The WorkflowTemplate mounts the Secret at `/etc/octoba/git`. The work step reads only the keys for the transports it uses. It checks out the repo's `branch` when the repo sets it. It never prompts for credentials.

### SSH

`octoba work` passes the private key to Git with `GIT_SSH_COMMAND`. When the Secret has `ssh-knownhosts`, it verifies host keys with that file. Otherwise it uses the work image's known hosts.

### HTTPS

The GitHub App installation must access the repository and grant Contents read permission. `octoba work` uses an installation token for each HTTPS repo:

1. Read the app ID and PEM from the Secret and `githubInstallationId` from the work ConfigMap.
2. Sign a JWT with the PEM. The JWT has the app ID as `iss`, an issued time, and an expiry no more than 10 minutes ahead.
3. Use `githubInstallationId`. Without one, read `GET /repos/<owner>/<repo>/installation`.
4. Exchange the JWT for an installation token for the installation.
5. Configure the `gh` CLI as Git's credential helper for the host.
6. Run `git clone` with the installation token in `GH_TOKEN`.

The clone token stays in the clone environment. It never goes into a clone URL, the work ConfigMap, or the repository config. The clone uses a temporary `GH_CONFIG_DIR`, so it keeps no login after the clone. A retry mints a new token. The token lasts one hour.

The work step groups repos by installation, so it mints one token per installation. It sets `GIT_TERMINAL_PROMPT=0` for every clone.

### Commands

`octoba work` gives the workflow command an installation token, so the command can run `gh` and Git over HTTPS. It uses the HTTPS repo that sets `workingDir`. When no HTTPS repo sets it, it uses the first HTTPS repo. It sets `GH_TOKEN` for `github.com`. For a GitHub Enterprise Server host, it sets `GH_HOST` and `GH_ENTERPRISE_TOKEN`. It configures `gh` as the Git credential helper for the host in the command environment, so Git gets the token from `gh` without writing it to a file.

The token stays in the command environment. Octoba never writes it to a file, an argument, the work ConfigMap, or output. The command can use it until it expires. Only that installation is available to the command.

The work image includes `git` and `gh` on `PATH`. See [Work Image](release.md#work-image).

## Failure

A missing or invalid PEM, a failed installation lookup, a failed token exchange, or a clone failure fails the step with exit code 1. The step does not run the command or publish output. See [Work](work.md#failure).
