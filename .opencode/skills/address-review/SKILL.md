---
name: address-review
description: Addresses one review comment from an ocr scan JSON result and opens or updates its pull request in container mode. Use when a workflow receives a review comment or the user asks to address, fix, or work through a finding from an ocr scan or a code review report.
---

# Address Review

Fix one review comment per run, so the change stays reviewable. The comment is a finding. The fix belongs in the source.

## Definitions

- **Comment** — one review comment from an `ocr scan` JSON result. It has `path`, `content`, `start_line`, `end_line`, `category`, and `severity`. It may also have `suggestion_code`, `existing_code`, and `thinking`.
- **Review branch** — `review/<path>-<start_line>-<end_line>`, lowercased, with every run of characters other than ASCII letters, digits, `.`, `_`, and `-` replaced by `-`, and leading or trailing `.` and `-` trimmed. It has no version suffix.
- **Base branch** — the branch checked out when the workflow starts.

## Container mode

Both scripts sit beside `SKILL.md`. Run `sh scripts/in-kubernetes.sh` from that directory. It prints `true` when `KUBERNETES_SERVICE_HOST` has a value, and `false` otherwise. Container mode applies only when it prints `true`.

## Input

In a workflow, read the comment from `/inputs/body.json`. When the user names a JSON file or gives the comment fields, use that.

## Steps

1. **Read the comment.** Read the review comment. Stop and report when it lacks `path` or `content`. Record the path, line range, category, and severity.

2. **Find the review branch in container mode.** Record the current branch as the base branch. Compute the review branch from the comment. Run `sh scripts/open-review-prs.sh <branch>`. It prints the number, branch, and URL of each open pull request whose branch is `<branch>`. When it prints a line, check out that pull request branch with `gh pr checkout <number>` and keep the pull request number and URL so the fix changes the existing pull request. When it prints nothing, continue on the base branch. When the script fails, report the error and stop.

3. **Verify against the code.** Find the code the comment describes and compare it with the current source, because the `existing_code` snippet can be stale. If the code already has the fix, report the stale comment and stop. A suggested change is a proposal, not a patch. Adapt it to the surrounding code and the repository's conventions.

4. **Implement the fix.** Make the smallest change that resolves the comment. Follow the repository's instructions and prose rules. Do not fix other comments.

5. **Bump the version** when the repository tracks a version for its output. Bump once per branch, not once per comment. Find the documented version source and its bump levels, then apply the level the branch's change calls for. Skip the bump when the branch already has one covering its work or the repository has no version.

6. **Verify.** Read the testing rules, such as `docs/testing.md`. Test the affected package and build the whole project. Add or adjust tests when the comment describes untested or wrongly tested behavior. Report a pre-existing failure as unrelated and show why.

7. **Push the fix in container mode.** When files changed and an open pull request was found, commit and push to its branch so the existing pull request updates. When files changed and no open pull request was found, create the review branch, commit and push it, and open a pull request against the base branch. Include a description of the review comment and its severity in the pull request description. Keep existing description content when updating a pull request. When nothing changed, push nothing and open no pull request.

8. **Report** the severity, category, source path, and line range. Also report what changed, the version bump or why none was needed, and the verification result. In container mode, also report the new or updated pull request URL, or that nothing changed.

## Blocking behavior

- **No comment** — say there is nothing to address and stop.
- **Missing path or content** — report the missing field and stop.
- **Verification cannot run** — name the command that could not run and why, and report the comment as addressed but unverified.
