#!/usr/bin/env bash
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Acceptance run for stackweaver_ssh_key and its data source, against a live Stackweaver stack
# through dev_overrides. Each check names the spec criterion it proves:
#   R<n>  spec/resources/tfe_ssh_key.md      acceptance criterion n
#   D<n>  spec/data-sources/tfe_ssh_key.md   acceptance criterion n
#   RT    the resource spec's runtime criterion
#
# Environment:
#   TFE_TOKEN                     (required) a token that may manage SSH keys and workspaces in the organization
#   STACKWEAVER_ACC_ORGANIZATION  (required) an existing organization the fixture creates its keys in
#   TFE_HOSTNAME                  (optional) default stackweaver.vhco.pro; the provider needs HTTPS
#   PROVIDER_BIN                  (optional) directory holding the built provider binary; default: builds into a temp dir
#
# Usage: test/fixtures/tfe_ssh_key/run.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
: "${TFE_TOKEN:?TFE_TOKEN must be set}"
: "${STACKWEAVER_ACC_ORGANIZATION:?STACKWEAVER_ACC_ORGANIZATION must name an existing organization}"
export TFE_HOSTNAME="${TFE_HOSTNAME:-stackweaver.vhco.pro}"
BASE="https://$TFE_HOSTNAME/api/v2"
ORG="$STACKWEAVER_ACC_ORGANIZATION"

pass() { echo "PASS $*" >&2; }
fail() { echo "FAIL $*" >&2; exit 1; }
check() { local id="$1" desc="$2"; shift 2; if "$@"; then pass "$id $desc"; else fail "$id $desc"; fi; }
api() { curl -sS -H "Authorization: Bearer $TFE_TOKEN" "$BASE$1"; }
status() { curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TFE_TOKEN" "$BASE$1"; }

WORK="$(mktemp -d)"
umask 077
if [ -z "${PROVIDER_BIN:-}" ]; then
  PROVIDER_BIN="$WORK/bin"
  (cd "$ROOT" && go build -o "$PROVIDER_BIN/terraform-provider-stackweaver" .)
fi
cat > "$WORK/terraformrc" <<EOT
provider_installation {
  dev_overrides {
    "vhco-pro/stackweaver" = "$PROVIDER_BIN"
  }
  direct {}
}
EOT
export TF_CLI_CONFIG_FILE="$WORK/terraformrc" TF_IN_AUTOMATION=1
cp -r "$HERE"/. "$WORK/fx"
FX="$WORK/fx"
RUN_ID="$(date +%s)-$RANDOM"
NAME="pv-ssh-$RUN_ID"
RENAMED="pv-ssh-renamed-$RUN_ID"
KEY="$WORK/id_ed25519"
ssh-keygen -q -t ed25519 -N "" -C "$NAME" -f "$KEY"
TF() { local dir="$1"; shift; terraform -chdir="$dir" "$@"; }
BASE_VARS=(-var "organization=$ORG" -var "run_id=$RUN_ID")
VARS=("${BASE_VARS[@]}" -var "key_path=$KEY")

cleanup() {
  local rc=$?
  TF "$FX/writeonly" destroy -auto-approve -input=false "${VARS[@]}" >/dev/null 2>&1 || true
  TF "$FX" destroy -auto-approve -input=false "${VARS[@]}" -var "name=$RENAMED" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  exit "$rc"
}
trap cleanup EXIT

# Read one resource's state values from `terraform show -json` (sensitive values included).
state_of() { TF "$1" show -json | jq -c --arg a "$2" '.values.root_module.resources[] | select(.address == $a) | .values'; }
plan_actions() { TF "$1" show -json "$2" | jq -c --arg a "$3" '[.resource_changes[] | select(.address == $a) | .change.actions[]]'; }

# ---- create (R1, R2, R3, D1, D2) ----------------------------------------------------------------
TF "$FX" apply -auto-approve -input=false -no-color "${VARS[@]}" -var "name=$NAME" >/dev/null
ID="$(TF "$FX" output -raw id)"
check R1 "id is set" test -n "$ID"
check R1 "the organization is the provider's" test "$(TF "$FX" output -raw organization)" = "$ORG"
KEY_JSON="$(api "/ssh-keys/$ID")"
check R1 "the API reads the key back with its name" test "$(jq -r '.data.attributes.name' <<<"$KEY_JSON")" = "$NAME"
check R1 "the organization lists it" test "$(api "/organizations/$ORG/ssh-keys?page%5Bsize%5D=100" | jq -r --arg id "$ID" '[.data[] | select(.id == $id)] | length')" = 1
check R2 "re-plan shows no changes" TF "$FX" plan -detailed-exitcode -input=false -no-color "${VARS[@]}" -var "name=$NAME" >/dev/null
check R3 "the API response carries only the name" test "$(jq -c '.data.attributes | keys' <<<"$KEY_JSON")" = '["name"]'
STATE="$(state_of "$FX" stackweaver_ssh_key.test)"
check R3 "state holds exactly id, name, organization, key, key_wo and key_wo_version" test "$(jq -c 'keys' <<<"$STATE")" = '["id","key","key_wo","key_wo_version","name","organization"]'
check R3 "state keeps key as configured, as upstream does" test "$(jq -r '.key' <<<"$STATE")" = "$(cat "$KEY")"
check R3 "key_wo and key_wo_version are null" test "$(jq -c '[.key_wo, .key_wo_version]' <<<"$STATE")" = '[null,null]'
check D1 "the data source finds the key by name" test "$(TF "$FX" output -raw ds_id)" = "$ID"
check D2 "the tfe_ssh_key data source finds the same key" test "$(TF "$FX" output -raw ds_alias_id)" = "$ID"

# ---- write-only key under the alias (R3, R8) ----------------------------------------------------
TF "$FX/writeonly" apply -auto-approve -input=false -no-color "${VARS[@]}" >/dev/null
WO_ID="$(TF "$FX/writeonly" output -raw id)"
WO_STATE="$(state_of "$FX/writeonly" tfe_ssh_key.test)"
check R3 "with key_wo, state holds no key" test "$(jq -c '[.key, .key_wo]' <<<"$WO_STATE")" = '[null,null]'
check R3 "with key_wo, the generated key appears nowhere in the state file" bash -c '! terraform -chdir="$1" state pull | grep -qF "$(tail -n 2 "$2" | head -n 1)"' _ "$FX/writeonly" "$KEY"
check R8 "tfe_ssh_key re-plans clean" TF "$FX/writeonly" plan -detailed-exitcode -input=false -no-color "${VARS[@]}" >/dev/null
check R8 "the alias key exists in the organization" test "$(status "/ssh-keys/$WO_ID")" = 200
TF "$FX/writeonly" destroy -auto-approve -input=false -no-color "${VARS[@]}" >/dev/null
check R8 "the alias key is gone after destroy (404)" test "$(status "/ssh-keys/$WO_ID")" = 404

# ---- rename in place (R4) -----------------------------------------------------------------------
TF "$FX" plan -input=false -no-color -out="$WORK/rename.plan" "${VARS[@]}" -var "name=$RENAMED" >/dev/null
check R4 "changing name is an in-place update" test "$(plan_actions "$FX" "$WORK/rename.plan" stackweaver_ssh_key.test)" = '["update"]'
TF "$FX" apply -auto-approve -input=false -no-color "$WORK/rename.plan" >/dev/null
check R4 "the id is unchanged" test "$(TF "$FX" output -raw id)" = "$ID"
check R4 "the API reads the new name" test "$(api "/ssh-keys/$ID" | jq -r '.data.attributes.name')" = "$RENAMED"
check R4 "re-plan after the rename shows no changes" TF "$FX" plan -detailed-exitcode -input=false -no-color "${VARS[@]}" -var "name=$RENAMED" >/dev/null

# ---- import by id (R5) --------------------------------------------------------------------------
IMPORT_VARS=(-var "organization=$ORG" -var "key_path=$KEY" -var "name=$RENAMED")
TF "$FX/import" import -input=false -no-color "${IMPORT_VARS[@]}" stackweaver_ssh_key.imported "$ID" >/dev/null
IMPORTED="$(state_of "$FX/import" stackweaver_ssh_key.imported)"
check R5 "import by id reads id, name and organization" test "$(jq -r '[.id, .name, .organization] | join("/")' <<<"$IMPORTED")" = "$ID/$RENAMED/$ORG"
check R5 "an imported key holds no key in state" test "$(jq -c '.key' <<<"$IMPORTED")" = null
TF "$FX/import" plan -input=false -no-color -out="$WORK/import.plan" "${IMPORT_VARS[@]}" >/dev/null
check R5 "the first plan after import updates in place, never replaces" test "$(plan_actions "$FX/import" "$WORK/import.plan" stackweaver_ssh_key.imported)" = '["update"]'
TF "$FX/import" apply -auto-approve -input=false -no-color "$WORK/import.plan" >/dev/null
check R5 "after that apply, re-plan shows no changes" TF "$FX/import" plan -detailed-exitcode -input=false -no-color "${IMPORT_VARS[@]}" >/dev/null
TF "$FX/import" state rm stackweaver_ssh_key.imported >/dev/null
TF "$FX/import" import -input=false -no-color "${IMPORT_VARS[@]}" stackweaver_ssh_key.imported "$ORG/$ID" >/dev/null
check R5 "import by <organization>/<id> reads the same key" test "$(state_of "$FX/import" stackweaver_ssh_key.imported | jq -r '[.id, .organization] | join("/")')" = "$ID/$ORG"
TF "$FX/import" state rm stackweaver_ssh_key.imported >/dev/null

# ---- assign to a workspace (R6, RT) and unassign (R7) -------------------------------------------
WS_ID="$(TF "$FX" output -raw workspace_id)"
check R6 "before assignment the workspace payload has no ssh-key relationship" test "$(api "/workspaces/$WS_ID" | jq -c '.data.relationships["ssh-key"]')" = null
TF "$FX" plan -input=false -no-color -out="$WORK/assign.plan" "${VARS[@]}" -var "name=$RENAMED" -var assign=true >/dev/null
check R6 "assigning is an in-place workspace update" test "$(plan_actions "$FX" "$WORK/assign.plan" stackweaver_workspace.test)" = '["update"]'
TF "$FX" apply -auto-approve -input=false -no-color "$WORK/assign.plan" >/dev/null
check R6 "ssh_key_id round-trips into state" test "$(TF "$FX" output -raw workspace_ssh_key_id)" = "$ID"
check RT "the workspace payload carries relationships.ssh-key with the key" test "$(api "/workspaces/$WS_ID" | jq -r '.data.relationships["ssh-key"].data.id')" = "$ID"
check R6 "re-plan after assignment shows no changes" TF "$FX" plan -detailed-exitcode -input=false -no-color "${VARS[@]}" -var "name=$RENAMED" -var assign=true >/dev/null
TF "$FX" plan -input=false -no-color -out="$WORK/unassign.plan" "${VARS[@]}" -var "name=$RENAMED" >/dev/null
check R7 "removing ssh_key_id is an in-place workspace update" test "$(plan_actions "$FX" "$WORK/unassign.plan" stackweaver_workspace.test)" = '["update"]'
TF "$FX" apply -auto-approve -input=false -no-color "$WORK/unassign.plan" >/dev/null
check R7 "ssh_key_id is empty in state" test "$(TF "$FX" output -raw workspace_ssh_key_id)" = ""
check R7 "the workspace payload drops relationships.ssh-key" test "$(api "/workspaces/$WS_ID" | jq -c '.data.relationships["ssh-key"]')" = null
check R7 "the key itself survives unassignment" test "$(status "/ssh-keys/$ID")" = 200
check R7 "re-plan after unassignment shows no changes" TF "$FX" plan -detailed-exitcode -input=false -no-color "${VARS[@]}" -var "name=$RENAMED" >/dev/null

# ---- missing name (D3) --------------------------------------------------------------------------
# Terraform wraps long diagnostics, so the output is joined onto one line before matching.
MISSING_OUT="$(TF "$FX/missing" plan -input=false -no-color "${BASE_VARS[@]}" 2>&1 | tr -s ' \n' ' ' || true)"
check D3 "a name no key carries fails the read" grep -q "could not find SSH key $ORG/pv-ssh-missing-$RUN_ID" <<<"$MISSING_OUT"

# ---- refusal (R10) ------------------------------------------------------------------------------
REFUSAL_OUT="$(TF "$FX/refusal" apply -auto-approve -input=false -no-color "${BASE_VARS[@]}" 2>&1 | tr -s ' \n' ' ' || true)"
check R10 "a value that is not a private key fails the apply" grep -q "Error creating SSH key" <<<"$REFUSAL_OUT"
check R10 "the API refuses it with 422" test "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $TFE_TOKEN" -H 'Content-Type: application/vnd.api+json' \
  --data "{\"data\":{\"type\":\"ssh-keys\",\"attributes\":{\"name\":\"pv-ssh-refused-$RUN_ID\",\"value\":\"SSH-KEY-CONTENT\"}}}" "$BASE/organizations/$ORG/ssh-keys")" = 422
check R10 "and creates nothing" test "$(api "/organizations/$ORG/ssh-keys?page%5Bsize%5D=100" | jq -r --arg n "pv-ssh-refused-$RUN_ID" '[.data[] | select(.attributes.name == $n)] | length')" = 0

# ---- destroy (R9) -------------------------------------------------------------------------------
TF "$FX" destroy -auto-approve -input=false -no-color "${VARS[@]}" -var "name=$RENAMED" >/dev/null
check R9 "the key is gone after destroy (404)" test "$(status "/ssh-keys/$ID")" = 404
check R9 "the organization no longer lists it" test "$(api "/organizations/$ORG/ssh-keys?page%5Bsize%5D=100" | jq -r --arg id "$ID" '[.data[] | select(.id == $id)] | length')" = 0

echo "ALL PASS (run $RUN_ID)"
