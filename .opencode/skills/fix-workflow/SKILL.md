---
name: fix-workflow
description: Fixes one failed GitHub Actions workflow run and opens or updates its pull request in container mode. Use when a workflow receives a failed workflow run or the user asks to fix, diagnose, or repair a failed CI workflow or release run.
---

# Fix Workflow

Fix one failed GitHub Actions workflow run per run, so the change stays reviewable. Fix the cause in the source, not the check.

## Definitions

- **Failure run** — one GitHub Actions `workflow_run` webhook payload. The `workflow_run` object holds `id`, `name`, `head_branch`, `head_sha`, `conclusion`, and `html_url`.
- **Fix branch** — `fix/<workflow>-<run-id>`, lowercased, with every run of characters other than ASCII letters, digits, `.`, `_`, and `-` in `<workflow>` replaced by `-`, and leading or trailing `.` and `-` trimmed. It has no version suffix.
- **Base branch** — the branch checked out when the workflow starts. It is the target branch of the fix pull request.

## Container mode

Both scripts sit beside `SKILL.md`. Run `sh scripts/in-kubernetes.sh` from that directory. It prints `true` when `KUBERNETES_SERVICE_HOST` has a value, and `false` otherwise. Container mode applies only when it prints `true`.

## Input

In a workflow, read the failure run from `/inputs/body.json`. When the user names a JSON file or gives the run fields, use that.

## Steps

1. **Read the failure run.** Read `workflow_run` from the payload. Stop and report when `workflow_run` is absent or lacks `id`, `name`, `head_branch`, `conclusion`, or `html_url`.

2. **Read the failure logs.** Run `gh run view <id>` to list the failed jobs and steps. Run `gh run view <id> --log-failed` to read the failed log. When the payload has `repository.full_name`, pass `--repo <full_name>`. Stop and report the run URL and error when `gh` cannot read the run.

3. **Find the fix branch in container mode.** Record the current branch as the base branch. Compute the fix branch from the workflow name and run id. Run `sh scripts/open-fix-prs.sh <branch>`. It prints the number, branch, and URL of each open pull request whose branch is `<branch>`. When it prints a line, check out that pull request branch with `gh pr checkout <number>` and keep the pull request number and URL so the fix changes the existing pull request. When it prints nothing, continue on the base branch. When the script fails, report the error and stop.

4. **Diagnose the failure.** Find the failing job, step, and command in the log. Check the code at the current base branch. When the failure is already fixed on the base branch, report the stale failure and stop without changes.

5. **Implement the fix.** Make the smallest change that fixes the failed cause. Follow the repository's instructions and prose rules. Do not delete, skip, or weaken a check or test to make it pass.

6. **Bump the version** when the repository tracks a version for its output. Bump once per branch, not once per run. Find the documented version source and its bump levels, then apply the level the branch's change calls for. Skip the bump when the branch already has one covering its work or the repository has no version.

7. **Verify.** Read the testing rules, such as `docs/testing.md`. Run the failed command or test and the affected package tests, then build the whole project. Report a pre-existing failure as unrelated and show why. When the failure still reproduces, fix it or report why it cannot be fixed in this run and push nothing.

8. **Push the fix in container mode.** When files changed and an open pull request was found, commit and push to its branch so the existing pull request updates. When files changed and no open pull request was found, create the fix branch, commit and push it, and open a pull request against the base branch. Include the workflow name, run URL, conclusion, what changed, and the verification result in the pull request description. Keep existing description content when updating a pull request. When nothing changed, push nothing and open no pull request.

9. **Report** the workflow name, run URL, conclusion, what changed, the version bump or why none was needed, and the verification result. In container mode, also report the new or updated pull request URL, or that nothing changed.

## Blocking behavior

- **No failure run** — say there is no failed workflow run and stop.
- **Missing run field** — report the missing field and stop.
- **Failure logs cannot be read** — report the run URL and the `gh` error and stop.
- **Failure cannot be reproduced or fixed** — report the diagnosis and why, and push nothing.
- **Verification cannot run** — name the command that could not run and why, and report the fix as unverified.
