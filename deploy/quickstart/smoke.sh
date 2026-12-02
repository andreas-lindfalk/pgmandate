#!/usr/bin/env bash
# The quickstart, end to end, through the public APIs only: what a newcomer
# does in the UI, as calls. CI runs it on a fresh quickstart; it can also be
# run by hand after `docker compose -f deploy/quickstart/compose.yaml up -d`.
#
# Needs curl and jq.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
compose=(docker compose -f "$here/compose.yaml")
url="${PGMANDATE_URL:-http://localhost:8585}"

fail() { echo "smoke: $*" >&2; exit 1; }

# call PATH TOKEN BODY [TENANT]: a Connect call in JSON.
call() {
  local path="$1" token="$2" body="$3" tenant="${4:-}"
  local headers=(-H "Content-Type: application/json")
  [ -n "$token" ] && headers+=(-H "Authorization: Bearer $token")
  [ -n "$tenant" ] && headers+=(-H "Mandate-Tenant: $tenant")
  curl -sS --fail-with-body "${headers[@]}" -d "$body" "$url$path"
}

echo "smoke: waiting for the server"
for _ in $(seq 1 90); do
  curl -sf "$url/healthz" >/dev/null 2>&1 && break
  sleep 2
done
curl -sf "$url/healthz" >/dev/null || fail "the server did not come up"
curl -sf "$url/health" >/dev/null || fail "the health check is not at /health too, for platforms that reserve /healthz"

echo "smoke: the setup link, from the log"
link="$("${compose[@]}" logs pgmandate 2>&1 | grep -o "$url/setup#[A-Za-z0-9_-]*" | tail -1)"
[ -n "$link" ] || fail "no setup link in the log"
setup_token="${link#*#}"
pending="$(call /mandate.v1.AuthService/SignInMethods "" '{}' | jq -r '.setupPending')"
[ "$pending" = "true" ] || fail "the sign-in page does not say setup is pending"

session="$(call /mandate.v1.AuthService/SetUp "" "$(jq -n --arg t "$setup_token" '{token: $t, organisation: "Smoke Co", name: "Sam", email: "sam@smoke.example"}')" | jq -r '.token')"
[ -n "$session" ] && [ "$session" != "null" ] || fail "setup gave no session"
if call /mandate.v1.AuthService/SetUp "" "$(jq -n --arg t "$setup_token" '{token: $t, organisation: "Again", name: "Sam", email: "sam@smoke.example"}')" >/dev/null 2>&1; then
  fail "the setup link worked twice"
fi
tenant="$(call /mandate.v1.AuthService/Me "$session" '{}' | jq -r '.tenants[0].tenantId')"
echo "smoke: set up tenant $tenant"

# The quickstart's setup file, staged as the README stages it, in a folder
# the container reads (this one, as /quickstart).
work="$here/.smoke"
rm -rf "$work" && mkdir -p "$work" && chmod a+rx "$work"
# A date well within a year, so the example's own date never fails CI.
valid_until="$(date -u -d '+300 days' +%F 2>/dev/null || date -u -v+300d +%F)"
# stage MARKER: removes the "# " from the lines under each comment that
# starts with MARKER, down to the next empty line.
stage() {
  awk -v m="# $1:" 'index($0, m) { on = 1; print; next } on && /^[[:space:]]*$/ { on = 0 } on { sub(/# /, "") } { print }'
}
pgm() { "${compose[@]}" exec -T pgmandate /pgmandate "$@"; }
owner="sam@smoke.example"

echo "smoke: the setup file is planned, then applied"
sed "s/until: .*/until: $valid_until/" "$here/setup.yaml" >"$work/1.yaml"
plan="$(pgm plan -as "$owner" -f /quickstart/.smoke/1.yaml)" || fail "the plan failed: $plan"
grep -q "+ tickets.create" <<<"$plan" && grep -q "+ helpdesk-bot" <<<"$plan" && grep -q "2 changes. Nothing was changed" <<<"$plan" || fail "the plan does not say what it would change: $plan"
[ "$(call /mandate.v1.ActionService/ListActions "$session" '{}' "$tenant" | jq -r '.actions | length')" = "0" ] || fail "a plan changed something"
applied="$(pgm apply -as "$owner" -f /quickstart/.smoke/1.yaml -yes)" || fail "the apply failed: $applied"
audience="$(sed -n 's/.*tickets.create: tell the receiver at [^ ]* its audience //p' <<<"$applied")"
[ -n "$audience" ] || fail "the apply did not say the action's audience: $applied"
grep -q "mnd_" <<<"$applied" && fail "the apply printed a token"
pgm plan -as "$owner" -f /quickstart/.smoke/1.yaml -fail-on-changes >/dev/null || fail "applied, the tenant is not as the file says"
agent_token="$(pgm agent token -as "$owner" -agent helpdesk-bot -days 1 | sed -n 's/^token //p')"
[ -n "$agent_token" ] || fail "no token for the agent the file registered"

echo "smoke: a proposal and a decision"
# The action is delivered to a receiver in the same container, as the
# README's quickstart does it.
"${compose[@]}" exec -d pgmandate /pgmandate receiver -tenant "$tenant" -audience "$audience"
# The first proposal goes as the README's does, from the command line and so
# over MCP; the later ones go as JSON over HTTP.
proposed="$(pgm propose -token "$agent_token" -action tickets.create -title "Printer jams" -rationale "The smoke test proposes." -payload '{"subject":"Printer jams"}' -key smoke:1)" || fail "the agent's proposal was refused: $proposed"
proposal="$(sed -n 's/.*"proposalId": *"\([^"]*\)".*/\1/p' <<<"$proposed" | head -1)"
[ -n "$proposal" ] && [ "$proposal" != "null" ] || fail "the agent's proposal was not made"
status="$(call /mandate.v1.ProposalService/ApproveProposal "$session" "$(jq -n --arg p "$proposal" '{id: $p, note: "Approved by the smoke test."}')" "$tenant" | jq -r '.proposal.status')"
[ "$status" = "approved" ] || fail "the approval answered $status"
echo "smoke: the receiver carries it out, and the agent reads its result"
delivery=""
# The receiver may still be starting: an attempt it misses is retried.
for _ in $(seq 1 90); do
  read="$(call /mandate.agent.v1.AgentService/GetProposal "$agent_token" "$(jq -n --arg p "$proposal" '{proposalId: $p}')")"
  delivery="$(jq -r '.proposal.delivery.status' <<<"$read")"
  # Anything but pending is final: done, or a failure to report at once.
  [ "$delivery" != "pending" ] && [ "$delivery" != "null" ] && break
  sleep 1
done
[ "$(jq -r '.proposal.status' <<<"$read")" = "approved" ] || fail "the agent reads $(jq -r '.proposal.status' <<<"$read")"
[ "$delivery" = "done" ] || fail "the delivery is $delivery: $(jq -c '.proposal.delivery' <<<"$read")"
jq -e '.proposal.resultJson | fromjson | .reference' <<<"$read" >/dev/null || fail "no result from the receiver: $(jq -c '.proposal' <<<"$read")"

echo "smoke: a mandate added to the file is one change, and then allows"
stage Mandate <"$work/1.yaml" >"$work/2.yaml"
plan="$(pgm plan -as "$owner" -f /quickstart/.smoke/2.yaml)" || fail "the plan of the mandate failed: $plan"
grep -q "helpdesk-bot may have tickets.\* carried out without a person" <<<"$plan" && grep -q "1 change. Nothing was changed" <<<"$plan" || fail "the plan does not say the mandate: $plan"
pgm apply -as "$owner" -f /quickstart/.smoke/2.yaml -yes >/dev/null || fail "the mandate was not applied"
second="$(call /mandate.agent.v1.AgentService/Propose "$agent_token" '{"action": "tickets.create", "title": "Printer jams again",
  "payloadJson": "{\"subject\":\"Printer jams again\"}", "idempotencyKey": "smoke:2", "rationale": "The smoke test proposes."}' | jq -r '.proposal.proposalId')"
allowed=""
for _ in $(seq 1 30); do
  allowed="$(call /mandate.agent.v1.AgentService/GetProposal "$agent_token" "{\"proposalId\": \"$second\"}" | jq -r '.proposal.status')"
  [ "$allowed" = "executed" ] && break
  sleep 1
done
[ "$allowed" = "executed" ] || fail "under the mandate the proposal is $allowed, not executed"

echo "smoke: a rule on facts, from the file and the stand-in checker"
# What the quickstart's facts steps do: the stand-in's key into the file, the
# action and its mandate uncommented, the stand-in started with the audience
# the apply prints, and the receiver stopped and started again with both
# actions' audiences.
checker_key="$(pgm checker key | sed -n 's/^public key  *//p')"
[ -n "$checker_key" ] || fail "the stand-in checker printed no public key"
stage Facts <"$work/2.yaml" | sed -e "s|PUT THE PUBLIC KEY HERE|$checker_key|" >"$work/3.yaml"
applied="$(pgm apply -as "$owner" -f /quickstart/.smoke/3.yaml -yes)" || fail "the facts were not applied: $applied"
refund_audience="$(sed -n 's/.*refunds.issue: tell the receiver at [^ ]* its audience //p' <<<"$applied")"
check_audience="$(sed -n 's/.*refunds.issue: tell the checker at [^ ]* its audience //p' <<<"$applied")"
[ -n "$refund_audience" ] && [ -n "$check_audience" ] || fail "the apply did not say the refund's audiences: $applied"
# Both run in the server's container, as the first receiver does.
start_stand_ins() {
  "${compose[@]}" exec -d pgmandate /pgmandate receiver -tenant "$tenant" -audience "$audience,$refund_audience"
  "${compose[@]}" exec -d pgmandate /pgmandate checker -tenant "$tenant" -audience "$check_audience" -facts /quickstart/facts/facts.json
}
# wait_up: until the server answers again.
wait_up() {
  for _ in $(seq 1 90); do
    curl -sf "$url/healthz" >/dev/null 2>&1 && return 0
    sleep 2
  done
  return 1
}
# A person stops the first receiver with ctrl-c. Here it runs detached in an
# image without a shell, so the container is restarted to stop it.
"${compose[@]}" restart pgmandate >/dev/null 2>&1 || fail "the container was not restarted"
wait_up || fail "the server did not come back after the restart"
start_stand_ins

# refund ORDER CLAIMED KEY WANT: proposes, waits until the proposal is
# executed (WANT executed), or until its check ended as WANT says (attested
# or refused) and the execution has said why it waits, and prints it as a
# person reads it.
refund() {
  local id read="" body
  body="$(jq -n --arg o "$1" --argjson paid "$2" --arg k "$3" '{action: "refunds.issue", title: ("Refund " + $o), idempotencyKey: $k,
    rationale: "The smoke test proposes.", payloadJson: ({order_id: $o, amount_paid: $paid} | tojson)}')"
  id="$(call /mandate.agent.v1.AgentService/Propose "$agent_token" "$body" | jq -r '.proposal.proposalId')"
  [ -n "$id" ] && [ "$id" != "null" ] || fail "the refund of $1 was not proposed"
  # The stand-in may still be starting: a check it misses is tried again.
  for _ in $(seq 1 90); do
    read="$(call /mandate.v1.ProposalService/GetProposal "$session" "{\"id\": \"$id\"}" "$tenant")"
    if [ "$4" = "executed" ]; then
      [ "$(jq -r '.proposal.status' <<<"$read")" = "executed" ] && break
    elif [ "$(jq -r '.proposal.facts.outcome // ""' <<<"$read")" = "$4" ] && [ "$(jq -r '.proposal.skipReason // ""' <<<"$read")" != "" ]; then
      break
    fi
    sleep 1
  done
  jq -c '.proposal | {status, skipReason, facts}' <<<"$read"
}
allowed="$(refund ORD-1002 35 smoke:facts:1 executed)"
[ "$(jq -r '.status' <<<"$allowed")" = "executed" ] || fail "a refund the facts confirm was not allowed: $allowed"
[ "$(jq -r '.facts.source' <<<"$allowed")" = "replica" ] || fail "the stand-in's facts are not marked as a replica's: $allowed"
# The record says 30 and the claim 25: both within the limit, so only the
# pair stops it.
mismatch="$(refund ORD-1003 25 smoke:facts:2 attested)"
[ "$(jq -r '.status' <<<"$mismatch")" = "pending" ] && [ "$(jq -r '.skipReason' <<<"$mismatch")" = "facts_mismatch" ] || fail "a claim the record disagrees with did not wait for it: $mismatch"
# A true claim over the limit: the condition reads the record.
over="$(refund ORD-1001 240 smoke:facts:2b attested)"
[ "$(jq -r '.status' <<<"$over")" = "pending" ] && [ "$(jq -r '.skipReason' <<<"$over")" = "condition_not_met" ] || fail "a record over the mandate's limit did not wait for the condition: $over"
unknown="$(refund ORD-9999 20 smoke:facts:3 refused)"
[ "$(jq -r '.status' <<<"$unknown")" = "pending" ] && [ "$(jq -r '.skipReason' <<<"$unknown")" = "facts_missing" ] || fail "an order the file does not hold did not wait: $unknown"
[ "$(jq -r '.facts.refusalJson | fromjson | .code' <<<"$unknown")" = "not_found" ] || fail "the stand-in did not refuse an order it does not hold: $unknown"

echo "smoke: the container made again keeps the stand-in's key and its records"
"${compose[@]}" up -d --force-recreate pgmandate >/dev/null 2>&1 || fail "the container was not made again"
wait_up || fail "the server did not come back"
start_stand_ins
again_allowed="$(refund ORD-1002 35 smoke:facts:4 executed)"
[ "$(jq -r '.status' <<<"$again_allowed")" = "executed" ] || fail "after the container was made again, the facts were not confirmed (a new key, or no facts file?): $again_allowed"

echo "smoke: back in with a sign-in link from the command line"
person_link="$("${compose[@]}" exec -T pgmandate /pgmandate sign-in-link -tenant "$tenant" -email sam@smoke.example | grep -o "$url/sign-in#[A-Za-z0-9_-]*")"
[ -n "$person_link" ] || fail "no sign-in link"
again="$(call /mandate.v1.AuthService/RedeemLink "" "$(jq -n --arg t "${person_link#*#}" '{token: $t}')" | jq -r '.token')"
name="$(call /mandate.v1.AuthService/Me "$again" '{}' | jq -r '.tenants[0].tenantName')"
[ "$name" = "Smoke Co" ] || fail "the sign-in link reached $name"

echo "smoke: ok"
