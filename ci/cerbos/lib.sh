#!/usr/bin/env bash
# Shared by the Cerbos patch stack jobs in .gitlab-ci-cerbos.yml.
# Run from the Guardian checkout; cerbos/ is the patch stack submodule.

release_tags=(--tags --match 'v[0-9]*' --exclude '*-*')

# The upstream commit under the stack in cerbos/.
# A release tag off upstream main, such as v0.23.1, wins over the merge base with main.
stack_base() {
  local stack="$1" merge_base tag
  merge_base="$(git -C cerbos merge-base "${stack}" origin/main)"
  if tag="$(git -C cerbos describe "${release_tags[@]}" --abbrev=0 "${stack}" 2>/dev/null)" \
    && git -C cerbos merge-base --is-ancestor "${merge_base}" "${tag}"; then
    git -C cerbos rev-parse "${tag}^{commit}"
  else
    printf '%s\n' "${merge_base}"
  fi
}

# The upstream release name of a commit in cerbos/, such as v0.58.0 or v0.58.0-12-g5424d0a3.
release_name() {
  git -C cerbos describe "${release_tags[@]}" "$1"
}

# Fails unless the token in the named variable is valid and carries every scope given.
require_scopes() {
  local name="$1" scopes scope
  shift
  scopes="$(gitlab_api "${name}" GET personal_access_tokens/self | jq -r '.scopes | join(" ")')"
  for scope in "$@"; do
    if [[ " ${scopes} " != *" ${scope} "* ]]; then
      echo "${name} lacks the ${scope} scope; it has: ${scopes}" >&2
      return 1
    fi
  done
}

# gitlab_api <token variable> <method> <path> [curl arguments]
gitlab_api() {
  local name="$1" method="$2" path="$3"
  shift 3
  curl \
    --fail-with-body \
    --silent \
    --show-error \
    --request "${method}" \
    --header "PRIVATE-TOKEN: ${!name:?}" \
    "$@" \
    "${CI_API_V4_URL}/${path}"
}

# Commits and tags carry the identity of the token's bot user.
use_bot_identity() {
  local username
  username="$(gitlab_api "$1" GET user | jq -r .username)"
  export GIT_AUTHOR_NAME="${username}" GIT_COMMITTER_NAME="${username}"
  export GIT_AUTHOR_EMAIL="${username}@noreply.${CI_SERVER_HOST}" GIT_COMMITTER_EMAIL="${username}@noreply.${CI_SERVER_HOST}"
}

# push_with_token <token variable> <project path> <git push arguments>
# Git reads the token from the environment when it runs the helper, so it never appears in an argument.
# The empty hooksPath skips the LFS pre-push hook that Runner installs during checkout.
push_with_token() {
  local name="$1" project="$2"
  shift 2
  git \
    -c core.hooksPath=/dev/null \
    -c credential.helper= \
    -c "credential.helper=!f() { printf 'username=ci\\npassword=%s\\n' \"\$${name}\"; }; f" \
    push \
    "${CI_SERVER_PROTOCOL}://ci@${CI_SERVER_FQDN}/${project}.git" \
    "$@"
}
