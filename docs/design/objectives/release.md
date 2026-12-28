# Release Objective

## Releases

* Octoba ships the CLI, the container image, and the Helm chart as versioned releases. See [Release](../experience/release.md) and [Helm](../experience/helm.md).
* Dev builds publish releases from `dev`.
* Production releases come from `main`.
* App and chart versions change independently.

## Upgrade

* An upgrade replaces resources in place and keeps existing workflows running.
* The CRD is alpha, so users re-apply repository configs with the current CLI after each upgrade. See [OctobaConfig](../experience/octoba-config.md).
* Work images use a binary from the same major version as the cluster.
