#!/usr/bin/env bash
# Fails a vX.Y.Z-nubusN release tag unless the newest upstream release under the cerbos/ stack is vX.Y.Z.
set -euo pipefail
# shellcheck source=ci/cerbos/lib.sh
. "$(dirname "$0")/lib.sh"

upstream_tag="${1%%-nubus*}"
git -C cerbos fetch --quiet --tags origin "+refs/heads/main:refs/remotes/origin/main"
base_name="$(release_name "$(stack_base "$(git -C cerbos rev-parse HEAD)")")"
if [ "${base_name}" != "${upstream_tag}" ] && [[ "${base_name}" != "${upstream_tag}"-* ]]; then
  echo "The release tag names ${upstream_tag}, but the cerbos/ stack is based on ${base_name}." >&2
  exit 1
fi
