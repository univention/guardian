#!/usr/bin/env bash
# rolemapper-e2e.sh <cerbos binary>
# Starts the built Cerbos with the test mapping in go/rolemapper/testdata/e2e and checks that
# requests carrying only guardianRoles are mapped. Fails if the binary lost the interceptor.
set -euo pipefail

cerbos="$(realpath "$1")"
data="$(cd "$(dirname "$0")/../../go/rolemapper/testdata/e2e" && pwd)"
log="${CI_PROJECT_DIR:-.}/rolemapper-e2e.log"

GUARDIAN_ROLE_MAPPING_FILE="${data}/mapping.json" "${cerbos}" server \
  --set=storage.driver=disk --set=storage.disk.directory="${data}/policies" >"${log}" 2>&1 &
pid=$!
trap 'kill "${pid}" 2>/dev/null || true' EXIT

tries=0
until curl -sf localhost:3592/_cerbos/health >/dev/null; do
  tries=$((tries + 1))
  [ "${tries}" -lt 30 ] || { echo "Cerbos did not start, see ${log}." >&2; exit 1; }
  sleep 1
done

failed=0
# expect <guardianRoles value> <position of the user> <expected text in the response>
expect() {
  response="$(curl -s localhost:3592/api/check/resources -d '{
    "requestId": "e2e",
    "principal": {"id": "anna", "roles": [], "attr": {"guardianRoles": ["'"$1"'"]}},
    "resources": [{"actions": ["view"], "resource": {"kind": "user", "id": "u1", "attr": {"position": "'"$2"'"}}}]
  }')"
  if [[ "${response}" == *"$3"* ]]; then
    echo "ok: $1 on $2: $3"
  else
    echo "FAILED: $1 on $2: expected $3, got ${response}" >&2
    failed=1
  fi
}

expect "my_ouadmin&udm:contexts:position=ou=schule1,dc=base" "cn=users,ou=schule1,dc=base" '"view":"EFFECT_ALLOW"'
expect "my_ouadmin&udm:contexts:position=ou=schule1,dc=base" "cn=users,ou=schule2,dc=base" '"view":"EFFECT_DENY"'
expect "does_not_exist" "cn=users,ou=schule1,dc=base" 'none of the guardianRoles [does_not_exist] is in the mapping'
exit "${failed}"
