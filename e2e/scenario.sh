#!/usr/bin/env bash
# Runs the provider through a beacon's life: create, change, drift, import and
# destroy. Expects BEACON_URL and BEACON_API_TOKEN for a beacon it may change.
set -euo pipefail
cd "$(dirname "$0")/.."

tofu=${TOFU:-tofu}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

go build -o "$work/bin/terraform-provider-beacon" .
cat >"$work/tofurc" <<EOF
provider_installation {
  dev_overrides { "thoughts-on-things/beacon" = "$work/bin" }
  direct {}
}
EOF
export TF_CLI_CONFIG_FILE="$work/tofurc"
cp e2e/config/main.tf "$work/"
cd "$work"

step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAILED: $*" >&2; exit 1; }
apply() { "$tofu" apply -no-color -auto-approve -var "motd=$1"; }

# expect_plan <0|2> <motd>: 0 for no changes, 2 for changes.
expect_plan() {
  local code=0
  "$tofu" plan -no-color -detailed-exitcode -var "motd=$2" >plan.txt || code=$?
  [[ $code == "$1" ]] || { cat plan.txt; fail "plan exited $code, expected $1"; }
}

api() {
  curl -fsS "$BEACON_URL/api/v1/config$1" -H "Authorization: Bearer $BEACON_API_TOKEN" \
    -H 'content-type: application/json' "${@:2}"
}

step "create, with a server restart"
apply one
expect_plan 0 one
[[ $("$tofu" output -raw motd) == one ]] || fail "the beacon doesn't have the MOTD"

step "change the running loadout"
apply two
expect_plan 0 two

step "drift is found and fixed"
api /apply -o /dev/null -d '{"config": {"apiVersion": "beacon-mc.io/v1", "kind": "Beacon",
  "spec": {"backups": {"schedule": {"frequency": "weekly"}}}}}'
expect_plan 2 two
grep -q '"weekly" -> "6h"' plan.txt || { cat plan.txt; fail "the plan doesn't show the drift"; }
apply two
expect_plan 0 two

step "import what the beacon runs"
"$tofu" state rm beacon_config.test
"$tofu" import -no-color -var motd=two beacon_config.test loadouts,backups,map
apply two
expect_plan 0 two

step "destroy unlocks the sections and keeps the settings"
"$tofu" destroy -no-color -auto-approve -var motd=two
live=$(api "")
jq -e '.config.manage == []' <<<"$live" >/dev/null || fail "sections are still locked"
jq -e '.config.spec.backups.schedule.frequency == "6h"' <<<"$live" >/dev/null || fail "the settings are gone"

printf '\nAll steps passed.\n'
