# Regressions

## Controller never deletes orphaned consumers

The controller leaves `octoba-` consumers that no `OctobaConfig` claims. A repository rename, a forced config or CRD deletion, or a consumer name change leaves a durable consumer that keeps collecting matching messages. The finalizer deletes only `status.consumer` and the name it computes now, so `octoba delete` does not remove an older name either. `specs/message-dispatch.md` requires the controller to delete consumers with no config on startup after the config list syncs.
