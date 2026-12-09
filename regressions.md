# Regressions

## Controller never deletes orphaned consumers

The controller leaves `octoba-` consumers that no `OctobaConfig` claims. A repository rename, a forced config or CRD deletion, or a consumer name change leaves a durable consumer that keeps collecting matching messages. The finalizer deletes only `status.consumer` and the name it computes now, so `octoba delete` does not remove an older name either. `specs/message-dispatch.md` requires the controller to delete consumers with no config on startup after the config list syncs.

## Chart deployments violate the restricted Pod Security Standard

The controller and webhooks deployments set no `securityContext`, so every rollout warns that the pod would violate `restricted:latest`. A restart on the lab cluster reported that the container must set `allowPrivilegeEscalation=false`, drop all capabilities, run as non-root, and use the `RuntimeDefault` seccomp profile. The chart templates need a pod and container security context that satisfies the standard on every deployment.
