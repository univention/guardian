#!/usr/bin/env bash
# Commits the image of a vX.Y.Z-nubusN release tag to main, with the tag as chart version.
# The errata build reads the compose file from Git, and a chart installed from Git reads values.yaml.
set -euo pipefail
# shellcheck source=ci/cerbos/lib.sh
. "$(dirname "$0")/lib.sh"

version="${CI_COMMIT_TAG#v}"
image="$(cat pushed/cerbos)"
if [[ "${image}" != "${EXTERNAL_PUBLIC_IMAGE_REGISTRY:?}/cerbos:${version}"@sha256:* ]]; then
  echo "pushed/cerbos holds ${image}, not the public image of ${CI_COMMIT_TAG}." >&2
  exit 1
fi
chart="helm/nubus-guardian/Chart.yaml"
main="origin/${CI_DEFAULT_BRANCH}"

require_scopes GITLAB_TOKEN api write_repository
use_bot_identity GITLAB_TOKEN

# A push loses the race against a merge to main; fetch and try again.
for attempt in 1 2 3; do
  git fetch --quiet origin "+refs/heads/${CI_DEFAULT_BRANCH}:refs/remotes/${main}"
  if ! git merge-base --is-ancestor "${CI_COMMIT_SHA}" "${main}"; then
    echo "${CI_COMMIT_TAG} is not on ${CI_DEFAULT_BRANCH}; leaving it alone."
    exit 0
  fi
  pinned="$(git show "${main}:${chart}" | sed -n 's/^version: "\(.*\)"$/\1/p')"
  if [ "${pinned}" != "${version}" ] \
    && [ "$(printf '%s\n' "${pinned}" "${version}" | sort -V | tail -n 1)" = "${pinned}" ]; then
    echo "${CI_DEFAULT_BRANCH} already pins the newer release ${pinned}."
    exit 0
  fi

  git checkout --quiet --detach "${main}"
  ci/cerbos/set-image.sh "${image}"
  sed -i "s/^version: .*/version: \"${version}\"/" "${chart}"
  helm-docs --chart-search-root=helm
  if git diff --quiet HEAD; then
    echo "${CI_DEFAULT_BRANCH} already pins ${image}."
    exit 0
  fi
  git add \
    univention-guardian/conffiles/usr/share/univention-guardian-server/docker-compose.yaml \
    helm/nubus-guardian/values.yaml \
    helm/nubus-guardian/README.md \
    "${chart}"
  git commit --quiet \
    --message "chore(release): pin the Cerbos image of ${CI_COMMIT_TAG}" \
    --message "The errata build reads the image from Git."
  # The pin changes nothing a pipeline on main would test or publish.
  if push_with_token GITLAB_TOKEN "${CI_PROJECT_PATH}" --push-option ci.skip "HEAD:refs/heads/${CI_DEFAULT_BRANCH}"; then
    exit 0
  fi
  echo "Push attempt ${attempt} failed." >&2
done
exit 1
