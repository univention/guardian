#!/usr/bin/env bash
# Points patches in the patch project at the stack that Guardian main pins,
# and tags a new stack as stack/<base>/<n>, so a rewritten stack stays reachable.
set -euo pipefail
# shellcheck source=ci/cerbos/lib.sh
. "$(dirname "$0")/lib.sh"

require_scopes CERBOS_PUSH_TOKEN write_repository
use_bot_identity CERBOS_PUSH_TOKEN

stack="$(git rev-parse HEAD:cerbos)"
git fetch --quiet origin "${CI_DEFAULT_BRANCH}"
pinned="$(git rev-parse FETCH_HEAD:cerbos)"
if [ "${pinned}" != "${stack}" ]; then
  echo "${CI_DEFAULT_BRANCH} pins ${pinned} by now, not ${stack}; its own pipeline moves patches."
  exit 0
fi
merge_request="$(git log -1 --format=%B | sed -n 's/^See merge request //p')"

git -C cerbos fetch --quiet --tags origin "+refs/heads/main:refs/remotes/origin/main"
base="$(stack_base "${stack}")"
base_name="$(release_name "${base}")"
patch_count="$(git -C cerbos rev-list --count "${base}..${stack}")"
stack_tags="$(git -C cerbos ls-remote --tags origin 'refs/tags/stack/*')"

refspecs=("+${stack}:refs/heads/patches")
if grep -q "^${stack}" <<< "${stack_tags}"; then
  echo "A stack tag already points to ${stack}; moving patches only."
else
  last="$(sed -n "s|.*refs/tags/stack/${base_name}/\([0-9]*\)$|\1|p" <<< "${stack_tags}" | sort -n | tail -n 1)"
  tag="stack/${base_name}/$((${last:-0} + 1))"
  git -C cerbos tag --annotate "${tag}" "${stack}" \
    --message "${tag}" \
    --message "Merge request: ${merge_request:-none}" \
    --message "Pipeline: ${CI_PIPELINE_URL}" \
    --message "Patches: ${patch_count} on ${base_name}"
  refspecs+=("refs/tags/${tag}")
  echo "Creating ${tag}"
fi
# Only patches is forced; an existing tag fails the push instead of moving.
cd cerbos
push_with_token CERBOS_PUSH_TOKEN "${CERBOS_PROJECT_PATH}" --atomic "${refspecs[@]}"
