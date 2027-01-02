# Webhooks Objective

## GitHub Webhooks

* Octoba can start event flows from GitHub webhooks. See [Webhooks](../experience/webhooks.md).

## Gateway

* An HTTPS gateway verifies the signature of each request.
* The gateway checks the repository and matches events and payload filters from repository configs. See [Webhooks Config](../experience/webhooks-config.md) and [Config](../experience/config.md#webhooks).
* The gateway publishes each matching payload to the configured NATS subjects.
* The controller starts workflows from those messages like any other trigger message.
