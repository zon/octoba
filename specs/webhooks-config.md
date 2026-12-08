# Webhooks Config Specification

## Purpose

Validate the webhook gateway config values, render them into the chart's `webhooks` ConfigMap, and derive the subjects the controller registers and the gateway publishes to. See [Webhooks Config Design](../docs/design/webhooks-config.md), [Webhooks Design](../docs/design/webhooks.md#subjects), [Helm Design](../docs/design/helm.md#webhooks), and [OctobaConfig](octoba-config.md#requirement-webhook-subjects).

## Requirements

### Requirement: Config Source

The Helm chart SHALL accept `webhooks.tls.secret`, `webhooks.tls.dnsNames`, and `webhooks.repos`. When `webhooks.enabled` is true, it SHALL render `tls.secret` and `repos` into the `webhooks` ConfigMap under the `webhooks.yaml` key.

The [controller](octoba-config.md#requirement-webhook-subjects) SHALL read the config from that ConfigMap. `octoba gateway` SHALL read it from the mounted `webhooks.yaml` file.

The config MUST set `tls.secret`. It MUST set `repos` to a list. Each repo MUST set `uri` and `secret` and MAY set `events` and `filters`. An omitted `events` list SHALL be empty. An omitted `filters` object SHALL impose no condition.

A config error MUST name the invalid field. The chart and the command MUST NOT deploy or run the gateway with an invalid config.

#### Scenario: Valid config

- GIVEN a config with a TLS Secret and one repo with a URI, events, filters, and a Secret
- WHEN the chart renders it
- THEN the `webhooks` ConfigMap holds the config
- AND the command accepts it

#### Scenario: Missing TLS Secret

- GIVEN a config without `tls.secret`
- WHEN the chart or the command reads the config
- THEN it reports an error naming the missing field

#### Scenario: Missing repo field

- GIVEN a repo without `uri` or `secret`
- WHEN the chart or the command reads the config
- THEN it reports an error naming the missing field

#### Scenario: Events default to empty

- GIVEN a repo that omits `events`
- WHEN the config is read
- THEN the repo has an empty event list

#### Scenario: Invalid ConfigMap content

- GIVEN a `webhooks` ConfigMap whose `webhooks.yaml` key does not hold valid config
- WHEN the controller reads it
- THEN it reports an error naming the key and the invalid field

### Requirement: Repo URI

A repo `uri` MUST contain a host and a non-empty path. Octoba SHALL normalize a URI by removing the scheme, removing a trailing slash, removing `.git`, and lowercasing it.

Two repos MUST NOT normalize to the same URI. A repeated URI MUST be an error that names the URI.

#### Scenario: URI is normalized

- GIVEN a repo URI of `HTTPS://GitHub.com/Zon/Octoba.git/`
- WHEN Octoba normalizes it
- THEN the URI is `github.com/zon/octoba`

#### Scenario: URI has no path

- GIVEN a repo URI of `github.com`
- WHEN the config is read
- THEN it reports an error naming the URI

#### Scenario: Duplicate normalized URI

- GIVEN repos with `github.com/zon/octoba` and `https://github.com/zon/octoba.git`
- WHEN the config is read
- THEN it reports an error naming the duplicated URI

### Requirement: Event Names

Each event name MUST be a non-empty NATS subject token. It MUST NOT contain `.`, `*`, `>`, or whitespace. Octoba SHALL lowercase event names and remove repeats.

An empty event list is valid and SHALL match every event.

#### Scenario: Events are normalized

- GIVEN a repo with events `Push` and `push`
- WHEN the config is read
- THEN the repo has one event, `push`

#### Scenario: Event with a dot

- GIVEN a repo with the event `pull_request.opened`
- WHEN the config is read
- THEN it reports an error naming the event

#### Scenario: Event with a wildcard or whitespace

- GIVEN a repo with an event holding `*`, `>`, or whitespace
- WHEN the config is read
- THEN it reports an error naming the event

#### Scenario: Empty event list

- GIVEN a repo with an empty `events` list
- WHEN the config is read
- THEN it accepts the repo

### Requirement: Payload Filters

A repo MAY set `filters` to an object with optional `require` and `reject` lists. An omitted object or an empty list SHALL impose no condition.

Each list entry MUST set `path` and `values`. `path` MUST be a non-empty dot-separated path of object keys, and no segment may be empty. `values` MUST be a non-empty list of non-empty strings.

The chart and the controller SHALL reject an invalid filter entry and name its field.

#### Scenario: Valid filters

- GIVEN a repo whose `filters` require `ref` in `refs/heads/main` and reject `sender.login` `dependabot[bot]`
- WHEN the config is read
- THEN it accepts the repo

#### Scenario: Empty filters

- GIVEN a repo that omits `filters`, or whose `require` and `reject` lists are empty
- WHEN the config is read
- THEN it accepts the repo

#### Scenario: Missing or empty path

- GIVEN a filter entry without `path`, with an empty path, or with an empty path segment
- WHEN the config is read
- THEN it reports an error naming the filter entry and `path`

#### Scenario: Missing, empty, or invalid values

- GIVEN a filter entry without `values`, with an empty list, or with an empty string
- WHEN the config is read
- THEN it reports an error naming the filter entry and `values`

#### Scenario: Invalid filter in the ConfigMap

- GIVEN a `webhooks` ConfigMap whose `webhooks.yaml` key holds an invalid filter entry
- WHEN the controller reads it
- THEN it reports an error naming the ConfigMap key and the invalid field

### Requirement: Subject Derivation

For a repo and event, the subject MUST be `github.<path>.<event>`, where `<path>` is the normalized repo URI without its host, meaning the part after the first `/`.

When a repo has an empty event list, its stream subject MUST be `github.<path>.>`. The gateway SHALL publish an event to `github.<path>.<event>` even when the configured list is empty.

Filters do not change the subjects. The command SHALL derive subjects from `events` only.

#### Scenario: Push subject

- GIVEN a repo URI of `github.com/zon/octoba` and the event `push`
- WHEN Octoba derives the subject
- THEN the subject is `github.zon/octoba.push`

#### Scenario: Empty event list subject

- GIVEN a repo URI of `github.com/zon/octoba` and an empty event list
- WHEN Octoba derives the stream subject
- THEN the subject is `github.zon/octoba.>`

#### Scenario: Several events

- GIVEN a repo with events `push` and `issues`
- WHEN Octoba derives the subjects
- THEN the subjects are `github.zon/octoba.issues` and `github.zon/octoba.push`
