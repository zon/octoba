# Webhooks Config Specification

## Purpose

Validate the Helm webhook gateway config values, render them into the chart's `webhooks` ConfigMap, and match repository URIs to their Secrets. See [Webhooks Config Design](../docs/design/experience/webhooks-config.md), [Webhooks Design](../docs/design/experience/webhooks.md#routing), [Config Webhooks](config.md#requirement-webhooks), and [OctobaConfig](octoba-config.md#requirement-webhook-routes).

## Requirements

### Requirement: Config Source

The Helm chart SHALL accept `webhooks.tls.secret`, `webhooks.tls.dnsNames`, and `webhooks.repos`. When `webhooks.enabled` is true, it SHALL render `tls.secret` and `repos` into the `webhooks` ConfigMap under the `webhooks.yaml` key.

`octoba gateway` SHALL read the config from the mounted `webhooks.yaml` file.

The config MUST set `tls.secret`. It MUST set `repos` to a list. Each repo MUST set `uri` and `secret`.

A config error MUST name the invalid field. The chart and the gateway MUST NOT deploy or run with an invalid config.

#### Scenario: Valid config

- GIVEN a config with a TLS Secret and one repo with a URI and a Secret
- WHEN the chart renders it
- THEN the `webhooks` ConfigMap holds the config
- AND the gateway accepts it

#### Scenario: Missing TLS Secret

- GIVEN a config without `tls.secret`
- WHEN the chart or the gateway reads the config
- THEN it reports an error naming the missing field

#### Scenario: Missing repo field

- GIVEN a repo without `uri` or `secret`
- WHEN the chart or the gateway reads the config
- THEN it reports an error naming the missing field

#### Scenario: Invalid config content

- GIVEN a `webhooks` ConfigMap whose `webhooks.yaml` key does not hold valid config
- WHEN the gateway reads it
- THEN it reports an error naming the invalid field
- AND it does not start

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
