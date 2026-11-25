#!/usr/bin/env bash
# Opens or updates the merge request that rebases the cerbos/ stack onto the newest upstream release,
# or onto upstream main with CERBOS_UPGRADE_TO=main.
# Like Renovate, it owns one branch, cerbos-patches, in both projects:
# it rebuilds the branch when the target or the pinned stack changes,
# closes its merge request once main contains the target,
# and leaves the branch alone once someone else has pushed to it.
set -euo pipefail
# shellcheck source=ci/cerbos/lib.sh
. "$(dirname "$0")/lib.sh"

branch="cerbos-patches"
merge_requests="projects/${CI_PROJECT_ID}/merge_requests"

require_scopes CERBOS_PUSH_TOKEN write_repository
require_scopes GITLAB_TOKEN api
use_bot_identity GITLAB_TOKEN

git -C cerbos fetch --quiet --tags origin "+refs/heads/main:refs/remotes/origin/main"
old_stack="$(git -C cerbos rev-parse HEAD)"
old_base="$(stack_base "${old_stack}")"
old_base_name="$(release_name "${old_base}")"
case "${CERBOS_UPGRADE_TO:-release}" in
  main) target="$(git -C cerbos rev-parse origin/main)" ;;
  release)
    tags="$(git -C cerbos tag --list 'v*' --sort=-v:refname)"
    target="$(git -C cerbos rev-parse "$(grep -E -m 1 '^v[0-9]+\.[0-9]+\.[0-9]+$' <<< "${tags}")^{commit}")"
    ;;
  *)
    echo "CERBOS_UPGRADE_TO must be release or main." >&2
    exit 1
    ;;
esac
target_name="$(release_name "${target}")"
title="chore(deps): rebase the Cerbos patches onto ${target_name}"

# The open merge request and the stack and target its branch was built from.
merge_request="$(gitlab_api GITLAB_TOKEN GET "${merge_requests}?state=opened&source_branch=${branch}" | jq -r '.[0].iid // empty')"
built_from="" built_to=""
if [ -n "${merge_request}" ]; then
  git fetch --quiet origin "${branch}"
  authors="$(git log --format=%ae "HEAD..FETCH_HEAD")"
  if grep -q -v -x -F "${GIT_AUTHOR_EMAIL}" <<< "${authors}"; then
    echo "Someone else pushed to !${merge_request}; leaving it alone."
    exit 0
  fi
  built_from="$(git log -1 --format='%(trailers:key=Cerbos-Stack-From,valueonly)' FETCH_HEAD)"
  built_to="$(git log -1 --format='%(trailers:key=Cerbos-Upgrade-To,valueonly)' FETCH_HEAD)"
fi

if git -C cerbos merge-base --is-ancestor "${target}" "${old_stack}"; then
  echo "cerbos/ already contains ${target_name}."
  if [ -n "${built_to}" ] && git -C cerbos merge-base --is-ancestor "${built_to}" "${old_stack}"; then
    gitlab_api GITLAB_TOKEN PUT "${merge_requests}/${merge_request}" --data state_event=close > /dev/null
    echo "Closed !${merge_request}, since ${CI_DEFAULT_BRANCH} contains its target."
  fi
  exit 0
fi
if [ "${built_from}" = "${old_stack}" ] && git -C cerbos merge-base --is-ancestor "${target}" "${built_to}"; then
  echo "!${merge_request} is up to date."
  exit 0
fi
if [ -z "${merge_request}" ] && gitlab_api GITLAB_TOKEN GET "${merge_requests}?state=closed&source_branch=${branch}" \
  | jq -e --arg title "${title}" 'any(.[]; .title == $title)' > /dev/null; then
  echo "A merge request for ${target_name} was closed without merging; skipping it, as Renovate does."
  exit 0
fi

if ! git -C cerbos rebase --quiet --onto "${target}" "${old_base}" "${old_stack}"; then
  git -C cerbos status
  echo "The stack does not rebase onto ${target_name} cleanly; rebase it by hand, see README.dev.md." >&2
  exit 1
fi
new_stack="$(git -C cerbos rev-parse HEAD)"
(cd cerbos && push_with_token CERBOS_PUSH_TOKEN "${CERBOS_PROJECT_PATH}" "+${new_stack}:refs/heads/${branch}")

git checkout --quiet -B "${branch}"
git add cerbos
if [ "${CERBOS_UPGRADE_TO:-release}" = "release" ]; then
  sed -i "s/^appVersion: .*/appVersion: \"${target_name#v}\"/" helm/nubus-guardian/Chart.yaml
  helm-docs --chart-search-root=helm
  git add helm/nubus-guardian/Chart.yaml helm/nubus-guardian/README.md
fi
git commit --quiet \
  --message "${title}" \
  --trailer "Cerbos-Stack-From: ${old_stack}" \
  --trailer "Cerbos-Upgrade-To: ${target}"

# A new merge request starts its own pipeline, so the first push skips the branch pipeline.
push_options=()
if [ -z "${merge_request}" ]; then
  push_options=(--push-option ci.skip)
fi
push_with_token GITLAB_TOKEN "${CI_PROJECT_PATH}" "${push_options[@]}" "+HEAD:refs/heads/${branch}"

old_count="$(git -C cerbos rev-list --count "${old_base}..${old_stack}")"
new_count="$(git -C cerbos rev-list --count "${target}..${new_stack}")"
git -C cerbos range-diff --no-color "${old_base}..${old_stack}" "${target}..${new_stack}" > range-diff.txt
# The fence is longer than any backtick run in the range-diff, so a patch cannot close it.
longest="$({ grep -o '`\+' range-diff.txt || true; } | awk '{ if (length > m) m = length } END { print m + 0 }')"
fence="$(printf '%*s' "$((longest < 3 ? 3 : longest + 1))" '' | tr ' ' '`')"
dropped=""
if [ "${new_count}" != "${old_count}" ]; then
  dropped=" Git dropped the others, as their changes are already upstream."
fi
release_notes=""
if [ "${CERBOS_UPGRADE_TO:-release}" = "release" ]; then
  release_notes=$'\n\nRelease notes: https://github.com/cerbos/cerbos/releases/tag/'"${target_name}"
fi
cat > description.md <<EOF
Rebases the Cerbos patch stack from \`${old_base_name}\` onto \`${target_name}\`.

| | Base | Stack |
|---|---|---|
| Old | \`${old_base_name}\` | \`${old_stack:0:8}\` |
| New | \`${target_name}\` | \`${branch}\` \`${new_stack:0:8}\` |

The rebase applied ${new_count} of ${old_count} patches without conflicts.${dropped}${release_notes}

\`\`\`sh
git -C cerbos fetch origin \\
    --tags \\
    ${branch} && \\
git -C cerbos range-diff \\
    ${old_base:0:8}..${old_stack:0:8} \\
    ${target:0:8}..FETCH_HEAD
\`\`\`

<details>
<summary>Range-diff</summary>

${fence}text
$(head -c 500000 range-diff.txt)
${fence}

</details>

cc ${CERBOS_UPGRADE_CC}
EOF

if [ -n "${merge_request}" ]; then
  gitlab_api GITLAB_TOKEN PUT "${merge_requests}/${merge_request}" \
    --data-urlencode "title=${title}" \
    --data-urlencode "description@description.md" \
    > /dev/null
  echo "Updated !${merge_request} for ${target_name}."
else
  gitlab_api GITLAB_TOKEN POST "${merge_requests}" \
    --data-urlencode "source_branch=${branch}" \
    --data-urlencode "target_branch=${CI_DEFAULT_BRANCH}" \
    --data-urlencode "title=${title}" \
    --data-urlencode "description@description.md" \
    > /dev/null
  echo "Opened the merge request for ${target_name}."
fi
