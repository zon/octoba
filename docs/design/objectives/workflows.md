# Workflows Objective

## Config

* Octoba turns a repository config into container workflows that run on Kubernetes.
* Each repository keeps its config in `.octoba/config.yaml`. See [Config](../experience/config.md).
* The repository owner applies the config to a cluster with the CLI. See [Commands](../experience/commands.md).

## Workflows

* A workflow runs a command or an OpenCode prompt in a container. See [Work](../experience/work.md), [OpenCode](../experience/opencode.md), and [OCR](../experience/ocr.md).
* A workflow can clone repositories, mount Secrets, accept JSON input, and publish JSON output. See [Git Auth](../experience/git-auth.md).
* Octoba runs each workflow as an Argo Workflow in the repository namespace. See [Argo Workflows](../experience/argo.md).
