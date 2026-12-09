#!/bin/sh
# Print the number, branch, and URL of open pull requests whose branch starts with update/.
set -eu

gh pr list --state open --limit 100 --json number,headRefName,url \
  --jq '.[] | select(.headRefName | startswith("update/")) | "\(.number)\t\(.headRefName)\t\(.url)"'
