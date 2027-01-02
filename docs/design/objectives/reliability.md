# Reliability Objective

## Dispatch

* Dispatch retries a message until it creates a workflow or runs out of attempts or time. See [Consumers](../experience/consumers.md).
* When dispatch or a work step fails, Octoba publishes a dead letter with the failure details. See [Dead Letter](../experience/dead-letter.md) and [Work](../experience/work.md).
* A trigger dead letter also carries the available source message details.
* A dead-letter subject can start a retry or alert workflow.

## Execution

* Octoba runs workflows at least once.
* Octoba prevents duplicate output messages and dead letters within the stream duplicate window.
* A retry may run the workflow command again.

## Availability

* A failed repository config does not stop other repositories or their dispatch. See [Controller](../experience/controller.md).
* Components wait for NATS when it is down and recover when it returns. See [NATS Connection](../experience/nats-connection.md).
