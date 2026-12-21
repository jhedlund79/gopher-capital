#!/usr/bin/env bash
# Global kill switch from the terminal.
# Usage: scripts/killswitch.sh engage|release|status [reason]
#   FLATTEN=1  also cancel open orders and close every position (needs the server)
# Tries the running server's API first (needs API_TOKEN in .env). If the
# server is not reachable, the switch is written straight to the database,
# so it is in force the moment the server starts. It never places orders
# except the closing sells of a flatten, which go through the active broker.
set -euo pipefail
cd "$(dirname "$0")/.."
val() { # value of KEY from env or .env, without printing anything else
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
action="${1:-status}"
reason="${2:-engaged from the terminal}"
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
url="http://$host:$port/api/v1/safeguards/kill-switch"
case "$action" in engage|release|status) ;; *) echo "usage: $0 engage|release|status [reason]" >&2; exit 2;; esac

token="$(val API_TOKEN)"
rauth=(); [[ -n "$token" ]] && rauth=(-H "Authorization: Bearer $token") # reads need it with API_READ_AUTH=true
if curl -fsS -m 3 "$url" ${rauth[@]+"${rauth[@]}"} >/dev/null 2>&1 || curl -fsS -m 3 "http://$host:$port/api/v1/health" >/dev/null 2>&1; then
  if [[ "$action" == "status" ]]; then curl -fsS ${rauth[@]+"${rauth[@]}"} "$url"; echo; exit 0; fi
  if [[ -z "$token" ]]; then echo "API_TOKEN is not set in .env" >&2; exit 1; fi
  engaged=false; [[ "$action" == "engage" ]] && engaged=true
  flatten=false; [[ "${FLATTEN:-}" == "1" ]] && flatten=true
  body="$(printf '{"engaged":%s,"reason":"%s","flatten":%s,"source":"cli"}' "$engaged" "${reason//\"/}" "$flatten")"
  curl -fsS -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d "$body" "$url"; echo
  exit 0
fi

echo "server not reachable at $host:$port: writing the kill switch to the database directly" >&2
if [[ "${FLATTEN:-}" == "1" ]]; then echo "note: FLATTEN needs the running server; positions were not closed" >&2; fi
(cd backend && go build -o bin/killswitch ./cmd/killswitch)
./backend/bin/killswitch -reason "$reason" "$action"
