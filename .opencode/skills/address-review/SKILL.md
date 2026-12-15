---
name: address-review
description: Addresses one review comment from an ocr scan JSON result. Use when a workflow receives a review comment or the user asks to address, fix, or work through a finding from an ocr scan or a code review report.
---

# Address Review

Fix one review comment per run, so the change stays reviewable. The comment is a finding. The fix belongs in the source.

## Definitions

- **Comment** — one review comment from an `ocr scan` JSON result. It has `path`, `content`, `start_line`, `end_line`, `category`, and `severity`. It may also have `suggestion_code`, `existing_code`, and `thinking`.

## Input

In a workflow, read the comment from `/inputs/body.json`. When the user names a JSON file or gives the comment fields, use that.

## Steps

1. **Read the comment.** Read the review comment. Stop and report when it lacks `path` or `content`. Record the path, line range, category, and severity.

2. **Verify against the code.** Find the code the comment describes and compare it with the current source, because the `existing_code` snippet can be stale. If the code already has the fix, report the stale comment and stop. A suggested change is a proposal, not a patch. Adapt it to the surrounding code and the repository's conventions.

3. **Implement the fix.** Make the smallest change that resolves the comment. Follow the repository's instructions and prose rules. Do not fix other comments.

4. **Bump the version** when the repository tracks a version for its output. Bump once per branch, not once per comment. Find the documented version source and its bump levels, then apply the level the branch's change calls for. Skip the bump when the branch already has one covering its work or the repository has no version.

5. **Verify.** Read the testing rules, such as `docs/testing.md`. Test the affected package and build the whole project. Add or adjust tests when the comment describes untested or wrongly tested behavior. Report a pre-existing failure as unrelated and show why.

6. **Report** the severity, category, source path, and line range. Also report what changed, the version bump or why none was needed, and the verification result.

## Blocking behavior

- **No comment** — say there is nothing to address and stop.
- **Missing path or content** — report the missing field and stop.
- **Verification cannot run** — name the command that could not run and why, and report the comment as addressed but unverified.
