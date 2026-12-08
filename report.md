Delete the OctobaConfig and wait for its finalizer

`octoba delete` now deletes the repository's `OctobaConfig` and its
OpenCode Secret, then waits for the controller finalizer to remove the
config. It no longer connects to NATS or plans deletions of dispatcher
state, consumers, WorkflowTemplates, work ConfigMaps, chart resources, or
other Secrets, so stream subjects, shared Secrets, chart resources, and
created Workflows stay.

The controller adds the finalizer to each reconciled config. When a config
has a deletion timestamp, it deletes the durable consumer and removes the
finalizer without rendering, pruning, or writing status. A failed consumer
delete keeps the finalizer so cleanup is retried.

Added tests for deleting the config and OpenCode Secret, keeping shared
resources and Workflows, idempotent deletes, waiting for the finalizer,
finalizer timeout errors, adding finalizers, finalizing without resource
changes, and keeping the finalizer when consumer deletion fails.

octoba-config-controller-ISbBNje
