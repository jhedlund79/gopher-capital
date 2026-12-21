#!/usr/bin/env bash
# Control the running simulation from the terminal.
# Usage: scripts/sim.sh status|start|pause|resume|emergency-stop|stop [reason]
#   CONTINUOUS=1 with start: no planned end (production mode); otherwise SIMULATION_DURATION_DAYS.
# Reads APP_HOST, APP_PORT and API_TOKEN from .env (or the environment).
set -euo pipefail
cd "$(dirname "$0")/.."
val() { # value of KEY from env or .env, without printing anything else
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
base="http://$host:$port/api/v1/simulation"
action="${1:-status}"
if [[ "$action" == "status" ]]; then
  token="$(val API_TOKEN)"
  rauth=(); [[ -n "$token" ]] && rauth=(-H "Authorization: Bearer $token") # reads need it with API_READ_AUTH=true
  curl -fsS ${rauth[@]+"${rauth[@]}"} "$base"; echo
  exit 0
fi
token="$(val API_TOKEN)"
if [[ -z "$token" ]]; then echo "API_TOKEN is not set in .env" >&2; exit 1; fi
if [[ "$action" == "start" ]]; then
  continuous=false; [[ "${CONTINUOUS:-}" == "1" ]] && continuous=true
  body="$(printf '{"name":"%s","continuous":%s}' "${2:-}" "$continuous")"
else
  body="$(printf '{"reason":"%s"}' "${2:-requested from terminal}")"
fi
curl -fsS -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d "$body" "$base/$action"; echo
