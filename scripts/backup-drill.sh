#!/usr/bin/env bash
# Back up the database now, copy it offsite (BACKUP_OFFSITE_DIR) and
# restore-drill the copy: integrity check, schema version, row counts.
# Usage: scripts/backup-drill.sh   (server must be running; reads .env)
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
[[ -n "$token" ]] || { echo "API_TOKEN is not set in .env" >&2; exit 1; }
base="http://$host:$port/api/v1"
auth=(-H "Authorization: Bearer $token")
echo "Backing up…"
curl -fsS -X POST "${auth[@]}" "$base/backups"; echo
echo "Restore drill on the newest copy…"
curl -fsS -X POST "${auth[@]}" "$base/backups/drill"; echo
