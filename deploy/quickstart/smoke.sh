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

echo "smoke: an agent, an action, a proposal and a decision"
agent="$(call /mandate.v1.AgentService/CreateAgent "$session" '{"name": "smoke-bot", "mode": "live"}' "$tenant" | jq -r '.agent.id')"
agent_token="$(call /mandate.v1.AgentService/IssueToken "$session" "$(jq -n --arg a "$agent" '{agentId: $a, days: 1}')" "$tenant" | jq -r '.secret')"
# The action is delivered to a receiver in the same container, as the
# README's quickstart does it.
audience="$(call /mandate.v1.ActionService/DefineAction "$session" '{"key": "tickets.create", "description": "Open a ticket", "risk": "low",
  "schemaJson": "{\"type\":\"object\",\"required\":[\"subject\"],\"properties\":{\"subject\":{\"type\":\"string\"}}}",
  "connector": "webhook", "connectorUrl": "http://127.0.0.1:8586/"}' "$tenant" | jq -r '.action.audience')"
[ -n "$audience" ] && [ "$audience" != "null" ] || fail "the action has no audience"
"${compose[@]}" exec -d pgmandate /pgmandate receiver -tenant "$tenant" -audience "$audience"
proposal="$(call /mandate.agent.v1.AgentService/Propose "$agent_token" '{"action": "tickets.create", "title": "Printer jams",
  "payloadJson": "{\"subject\":\"Printer jams\"}", "idempotencyKey": "smoke:1", "rationale": "The smoke test proposes."}' | jq -r '.proposal.proposalId')"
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

echo "smoke: a rule on facts, tried with the stand-in checker"
# What the README's facts steps do: the stand-in's key, an action checked at
# its address, the stand-in started with the audience that prints, and a
# mandate that decides on what the facts file holds.
checker_key="$("${compose[@]}" exec -T pgmandate /pgmandate checker key | sed -n 's/^public key  *//p')"
[ -n "$checker_key" ] || fail "the stand-in checker printed no public key"
refund_schema='{"type":"object","required":["order_id","amount_paid"],"properties":{"order_id":{"type":"string"},"amount_paid":{"type":"number"}}}'
refund_facts='{"type":"object","properties":{"order_id":{"type":"string"},"customer_id":{"type":"string"},"amount_paid":{"type":"number"}}}'
refund_action="$(jq -n --arg key "$checker_key" --arg schema "$refund_schema" --arg facts "$refund_facts" '{key: "refunds.issue", description: "Refund an order",
  risk: "low", mayExecute: true, schemaJson: $schema, connector: "webhook", connectorUrl: "http://127.0.0.1:8588/",
  factsSchemaJson: $facts, checkUrl: "http://127.0.0.1:8587/", factKeys: [$key], factPairs: [{claim: "amount_paid", fact: "amount_paid"}]}')"
defined="$(call /mandate.v1.ActionService/DefineAction "$session" "$refund_action" "$tenant")"
refund_audience="$(jq -r '.action.audience' <<<"$defined")"
check_audience="$(jq -r '.action.checkAudience' <<<"$defined")"
[ -n "$check_audience" ] && [ "$check_audience" != "null" ] || fail "the action has no check audience"
# Both run in the server's container, as the first receiver does.
start_stand_ins() {
  "${compose[@]}" exec -d pgmandate /pgmandate receiver -addr 127.0.0.1:8588 -tenant "$tenant" -audience "$refund_audience"
  "${compose[@]}" exec -d pgmandate /pgmandate checker -tenant "$tenant" -audience "$check_audience" -facts /facts/facts.json
}
start_stand_ins
grant="$(jq -n --arg a "$agent" '{agentId: $a, actions: ["refunds.issue"], maxRisk: "low", budgetCount: 10, policyRef: "SMOKE-FACTS-1", days: 1,
  condition: "facts.amount_paid <= 50"}')"
call /mandate.v1.MandateService/GrantMandate "$session" "$grant" "$tenant" >/dev/null || fail "the mandate on facts was not granted"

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
for _ in $(seq 1 90); do
  curl -sf "$url/healthz" >/dev/null 2>&1 && break
  sleep 2
done
curl -sf "$url/healthz" >/dev/null || fail "the server did not come back"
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
