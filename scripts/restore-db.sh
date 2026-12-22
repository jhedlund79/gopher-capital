#!/usr/bin/env bash
# Restore the SQLite database from a backup file.
# Usage: scripts/restore-db.sh FILE
# Stops the launchd agent (if installed), keeps the current database as
# <db>.before-restore-<time>, copies FILE into place, removes the WAL/SHM
# side files, verifies the copy with `PRAGMA integrity_check` when sqlite3
# is installed, and starts the agent again. Asks for confirmation (YES=1 skips).
# Works with macOS bash 3.2.
set -euo pipefail
cd "$(dirname "$0")/.."
file="${1:-}"
[[ -n "$file" && -f "$file" ]] || { echo "usage: $0 FILE (a .db from BACKUP_DIR)" >&2; exit 2; }
val() {
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
db="$(val DATABASE_PATH)"; db="${db:-./data/gopher-capital.db}"
label="com.gophercapital.server"
domain="gui/$(id -u)"
agent=0
if [[ "$(uname -s)" == Darwin ]] && launchctl print "$domain/$label" >/dev/null 2>&1; then agent=1; fi

if command -v sqlite3 >/dev/null 2>&1; then
  check="$(sqlite3 "$file" 'PRAGMA integrity_check;' 2>&1 | head -1)"
  [[ "$check" == ok ]] || { echo "refusing: $file fails integrity_check: $check" >&2; exit 1; }
fi
echo "This replaces $db with $file."
echo "Anything recorded after that backup (fills, orders) is lost from the local book;"
echo "if the broker traded since then, reconciliation will pause the session at startup."
if [[ "${YES:-}" != 1 ]]; then
  printf 'Type YES to continue: '
  read -r answer
  [[ "$answer" == YES ]] || { echo "cancelled"; exit 1; }
fi
if [[ $agent == 1 ]]; then launchctl bootout "$domain/$label" 2>/dev/null || true; sleep 2; fi
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
if curl -fsS -m 2 "http://$host:$port/api/v1/health" >/dev/null 2>&1; then
  echo "the server is still running: stop it first (Ctrl-C in make dev)" >&2
  exit 1
fi
stamp="$(date -u +%Y%m%d-%H%M%S)"
[[ -f "$db" ]] && mv "$db" "$db.before-restore-$stamp"
rm -f "$db-wal" "$db-shm"
cp -p "$file" "$db"
chmod 600 "$db"
echo "restored. The previous database is $db.before-restore-$stamp"
if [[ $agent == 1 ]]; then
  launchctl bootstrap "$domain" "$HOME/Library/LaunchAgents/$label.plist"
  echo "launchd agent started"
fi
