#!/bin/sh
# Print the number, branch, and URL of open pull requests for one branch.
set -eu

branch="${1:?usage: open-update-prs.sh <branch>}"
gh pr list --head "$branch" --state open --limit 100 --json number,headRefName,url \
  --jq '.[] | "\(.number)\t\(.headRefName)\t\(.url)"'
