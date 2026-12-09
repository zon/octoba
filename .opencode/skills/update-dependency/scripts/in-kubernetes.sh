#!/bin/sh
# Print true when running in a Kubernetes container, false otherwise.
set -eu

if [ -n "${KUBERNETES_SERVICE_HOST:-}" ]; then
  echo true
else
  echo false
fi
