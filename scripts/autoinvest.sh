#!/usr/bin/env bash
# Monthly investing (DECISIONS.md D-077). Arming is done on its page in the
# dashboard, where the plan, the checklist and the phrase are shown.
#   scripts/autoinvest.sh keys     store the keys of ITS OWN live Alpaca account in the macOS Keychain (prompts; never in .env)
#   scripts/autoinvest.sh status   show the plan, the lock and what blocks a purchase
#   scripts/autoinvest.sh disarm   stop real purchases now
set -euo pipefail
cd "$(dirname "$0")/.."
val() {
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
token="$(val API_TOKEN)"
base="http://$host:$port/api/v1/autoinvest"

case "${1:-status}" in
  keys)
    service="$(val AUTOINVEST_KEYCHAIN_SERVICE)"; service="${service:-gopher-capital-autoinvest-live}"
    strategy="$(val LIVE_KEYCHAIN_SERVICE)"; strategy="${strategy:-gopher-capital-alpaca-live}"
    [[ "$service" != "$strategy" ]] || { echo "AUTOINVEST_KEYCHAIN_SERVICE must differ from LIVE_KEYCHAIN_SERVICE, or the trading strategy's keys would be overwritten." >&2; exit 1; }
    echo "Use the keys of a live Alpaca account only for monthly investing, not the trading strategy's account."
    LIVE_KEYCHAIN_SERVICE="$service" ./scripts/live.sh keys
    echo "For monthly investing they are read when AUTOINVEST_MODE=live."
    ;;
  status)
    rauth=(); [[ -n "$token" ]] && rauth=(-H "Authorization: Bearer $token")
    curl -fsS ${rauth[@]+"${rauth[@]}"} "$base"; echo
    ;;
  disarm)
    [[ -n "$token" ]] || { echo "API_TOKEN is not set in .env" >&2; exit 1; }
    curl -fsS -X POST -H "Authorization: Bearer $token" -H "Content-Type: application/json" -d '{}' "$base/disarm"; echo
    ;;
  *)
    sed -n '4,6p' "$0"; exit 1 ;;
esac
