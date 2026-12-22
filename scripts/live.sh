#!/usr/bin/env bash
# Real-money lock (DECISIONS.md D-057).
#   scripts/live.sh keys     store the LIVE Alpaca key id and secret in the macOS Keychain (prompts; never in .env)
#   scripts/live.sh status   show mode, dry run, arming state, limits, exposure and what blocks arming
#   scripts/live.sh arm      arm live trading: shows the phrase, you type it exactly (server must be running)
#   scripts/live.sh disarm   stop new real-money entries (exits keep working)
set -euo pipefail
cd "$(dirname "$0")/.."
val() {
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
service="$(val LIVE_KEYCHAIN_SERVICE)"; service="${service:-gopher-capital-alpaca-live}"
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
token="$(val API_TOKEN)"
base="http://$host:$port/api/v1"

need_token() { [[ -n "$token" ]] || { echo "API_TOKEN is not set in .env" >&2; exit 1; }; }

case "${1:-status}" in
  keys)
    [[ "$(uname)" == "Darwin" ]] || { echo "The Keychain is macOS only." >&2; exit 1; }
    echo "Paste your LIVE Alpaca key id (starts with AK). It goes to the login Keychain under \"$service\", never to .env."
    read -r -p "Key id: " kid
    [[ "$kid" == AK* ]] || { echo "That does not look like a live key id (AK...). Paper keys start with PK." >&2; exit 1; }
    /usr/bin/security add-generic-password -U -s "$service" -a key_id -w "$kid"
    echo "Now paste the secret key when asked for the password data (twice; hidden). It is not passed on the command line."
    /usr/bin/security add-generic-password -U -s "$service" -a secret -w
    echo "Stored. The app reads them at startup when TRADING_MODE=live and LIVE_TRADING_ENABLED=true."
    echo "If macOS asks whether the server may use the item, choose Always Allow so it starts unattended."
    ;;
  status)
    rauth=(); [[ -n "$token" ]] && rauth=(-H "Authorization: Bearer $token")
    curl -fsS ${rauth[@]+"${rauth[@]}"} "$base/live"; echo
    ;;
  arm)
    need_token
    st="$(curl -fsS -H "Authorization: Bearer $token" "$base/live")"
    phrase="$(printf '%s' "$st" | sed -n 's/.*"phrase":"\([^"]*\)".*/\1/p')"
    [[ -n "$phrase" ]] || { echo "Could not read the live status: $st" >&2; exit 1; }
    echo "Arming lets the app send REAL-MONEY entry orders to Alpaca, up to the limits in the phrase."
    echo "Disarm any time with: make disarm-live   (or the kill switch)"
    echo
    echo "Type exactly:  $phrase"
    read -r -p "> " typed
    [[ "$typed" != *'"'* && "$typed" != *'\'* ]] || { echo "Phrase does not match." >&2; exit 1; }
    curl -sS -X POST -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
      -d "{\"phrase\":\"$typed\",\"source\":\"cli\"}" "$base/live/arm"; echo
    ;;
  disarm)
    need_token
    reason="${REASON:-disarmed from the terminal}"
    reason="${reason//\"/}"; reason="${reason//\\/}"
    curl -fsS -X POST -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
      -d "{\"reason\":\"$reason\",\"source\":\"cli\"}" "$base/live/disarm"; echo
    ;;
  *)
    sed -n '2,6p' "$0"; exit 1 ;;
esac
