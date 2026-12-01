#!/usr/bin/env bash
# Commits the image, the chart version and a debian/changelog entry of a vX.Y.Z-nubusN release tag to main,
# where the errata build and a chart installed from Git read them.
set -euo pipefail
shopt -s inherit_errexit
# shellcheck source=ci/cerbos/lib.sh
. "$(dirname "$0")/lib.sh"

version="${CI_COMMIT_TAG#v}"
image="$(cat pushed/cerbos)"
if [[ "${image}" != "${EXTERNAL_PUBLIC_IMAGE_REGISTRY:?}/cerbos:${version}"@sha256:* ]]; then
  echo "pushed/cerbos holds ${image}, not the public image of ${CI_COMMIT_TAG}." >&2
  exit 1
fi
chart="helm/nubus-guardian/Chart.yaml"
changelog="univention-guardian/debian/changelog"
main="origin/${CI_DEFAULT_BRANCH}"

# One changelog entry per annotation line, without the signature.
tag_entries() {
  git cat-file tag "${CI_COMMIT_TAG}" \
    | sed '1,/^$/d; /^-----BEGIN [A-Z ]*SIGNATURE-----$/,$d; /^[[:space:]]*$/d; s/^[[:space:]]*/  * /'
}

# Releases an UNRELEASED top version with the tag entries, or adds them under the next patch version.
add_changelog_entry() {
  local entries="" signer top trailer
  if [ "$(git cat-file -t "${CI_COMMIT_TAG}")" = "tag" ]; then
    entries="$(tag_entries)"
  fi
  if [ -n "${entries}" ]; then
    signer="$(git for-each-ref --format='%(taggername) %(taggeremail)' "refs/tags/${CI_COMMIT_TAG}")"
  else
    entries="  * Update the Cerbos image to ${version}."
    signer="${GIT_COMMITTER_NAME} <${GIT_COMMITTER_EMAIL}>"
  fi
  trailer=" -- ${signer}  $(date -R)"
  if head -n 1 "${changelog}" | grep -q ') UNRELEASED;'; then
    ENTRIES="${entries}" TRAILER="${trailer}" awk '
      NR == 1 { sub(/\) UNRELEASED;/, ") unstable;"); print; print ""; next }
      !done && /^ -- / { for (i = 1; i <= n; i++) print body[i]; print ENVIRON["ENTRIES"]; print ""; print ENVIRON["TRAILER"]; done = 1; next }
      !done { if ($0 != "") body[++n] = $0; next }
      { print }
    ' "${changelog}" >"${changelog}.new"
  else
    top="$(sed -n '1s/^[^ ]* (\([^)]*\)).*/\1/p' "${changelog}")"
    if ! [[ "${top}" =~ ^[0-9]+(\.[0-9]+)+$ ]]; then
      echo "Cannot raise the patch of version ${top} in ${changelog}." >&2
      return 1
    fi
    printf '%s (%s) unstable; urgency=medium\n\n%s\n\n%s\n\n' \
      "$(sed -n '1s/ .*//p' "${changelog}")" "${top%.*}.$((${top##*.} + 1))" "${entries}" "${trailer}" >"${changelog}.new"
    cat "${changelog}" >>"${changelog}.new"
  fi
  mv "${changelog}.new" "${changelog}"
}

require_scopes GITLAB_TOKEN api write_repository
use_bot_identity GITLAB_TOKEN

# A push loses the race against a merge to main; fetch and try again.
for attempt in 1 2 3; do
  git fetch --quiet origin "+refs/heads/${CI_DEFAULT_BRANCH}:refs/remotes/${main}"
  if ! git merge-base --is-ancestor "${CI_COMMIT_SHA}" "${main}"; then
    echo "${CI_COMMIT_TAG} is not on ${CI_DEFAULT_BRANCH}." >&2
    exit 1
  fi
  pinned="$(git show "${main}:${chart}" | sed -n 's/^version: "\(.*\)"$/\1/p')"
  if [ "${pinned}" != "${version}" ] \
    && [ "$(printf '%s\n' "${pinned}" "${version}" | sort -V | tail -n 1)" = "${pinned}" ]; then
    echo "${CI_DEFAULT_BRANCH} already pins the newer release ${pinned}." >&2
    exit 1
  fi

  git checkout --quiet --detach "${main}"
  ci/cerbos/set-image.sh "${image}"
  sed -i "s/^version: .*/version: \"${version}\"/" "${chart}"
  helm-docs --chart-search-root=helm
  if git diff --quiet HEAD; then
    echo "${CI_DEFAULT_BRANCH} already pins ${image}." >&2
    exit 1
  fi
  add_changelog_entry
  git add \
    "${changelog}" \
    univention-guardian/conffiles/usr/share/univention-guardian-server/docker-compose.yaml \
    helm/nubus-guardian/values.yaml \
    helm/nubus-guardian/README.md \
    "${chart}"
  git commit --quiet \
    --message "chore(release): pin the Cerbos image of ${CI_COMMIT_TAG}" \
    --message "The errata build reads the image and the changelog from Git."
  # The pin changes nothing a pipeline on main would test or publish.
  if push_with_token GITLAB_TOKEN "${CI_PROJECT_PATH}" --push-option ci.skip "HEAD:refs/heads/${CI_DEFAULT_BRANCH}"; then
    exit 0
  fi
  echo "Push attempt ${attempt} failed." >&2
done
exit 1
