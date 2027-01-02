# Cluster Objective

## Installation

* One Octoba installation serves every repository in a Kubernetes cluster.
* A cluster administrator installs the controller and optional webhook gateway with a Helm chart. See [Helm](../experience/helm.md).
* The administrator configures the NATS connection, stream, limits, TLS, and the repository namespaces that may run workflows. See [Cluster Config](../experience/cluster-config.md).

## Repositories

* Repository owners manage only their [repository config](../experience/config.md).
* They keep `.octoba/config.yaml` in the repository and use the CLI to apply or remove it. See [OctobaConfig](../experience/octoba-config.md) and [Commands](../experience/commands.md).
* The controller creates, updates, and deletes the Argo resources, stream subjects, consumers, and webhook routes for each config. See [Controller](../experience/controller.md).
* The controller rejects a config outside an allowed namespace or one that conflicts with another repository.

## Credentials

* The controller, gateway, and work steps share one NATS credential.
* Secrets for NATS, Git, OpenCode, OCR, and webhooks stay in Kubernetes. See [Git Auth](../experience/git-auth.md), [OpenCode](../experience/opencode.md), and [OCR](../experience/ocr.md).
* Repository configs hold no credentials.
