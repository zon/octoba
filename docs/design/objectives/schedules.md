# Schedules Objective

## Schedules

* A repository can start a workflow on a cron schedule. See [Schedule](../experience/schedule.md) and [Config](../experience/config.md#schedule).
* A schedule runs without a source message. See [Work](../experience/work.md).
* A schedule has the same workflow options as a trigger, except subject patterns, input, and input mapping.
* Octoba runs each schedule as an Argo CronWorkflow and updates it when the config changes.

## Non-Goals

* Manual runs or backfill
* Suspending a schedule without removing it
* More than one workflow per cron key
