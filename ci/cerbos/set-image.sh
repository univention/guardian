#!/usr/bin/env bash
# set-image.sh <registry>/<repository>:<tag>@<digest>
# Writes the Cerbos image into the compose file of the UCS package and into the chart defaults.
set -euo pipefail

image="$1"
if [[ "${image}" != */*:*@sha256:* ]]; then
  echo "Expected <registry>/<repository>:<tag>@<digest>, got ${image}." >&2
  exit 2
fi
path="${image#*/}"
repository="${path%%:*}"
tag="${path#*:}"

compose="univention-guardian/conffiles/usr/share/univention-guardian-server/docker-compose.yaml"
values="helm/nubus-guardian/values.yaml"
sed -i "s|^    image: .*/cerbos:.*|    image: ${image}|" "${compose}"
# The range ends at the first tag after cerbos:, which is cerbos.image.tag.
sed -i "/^cerbos:/,/^    tag:/ {
  s|^    repository: .*|    repository: \"${repository}\"|
  s|^    tag: .*|    tag: \"${tag}\"|
}" "${values}"

grep -F -x -q "    image: ${image}" "${compose}"
grep -F -x -q "    repository: \"${repository}\"" "${values}"
grep -F -x -q "    tag: \"${tag}\"" "${values}"
