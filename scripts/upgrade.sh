#!/usr/bin/env bash
# Safely install new code on the Mac that runs Gopher Capital unattended.
#
# Usage: scripts/upgrade.sh upgrade|rollback
#
# upgrade:
#   1. Refuses while the market is open and positions are open (FORCE=1 overrides).
#   2. Runs the backend tests, then builds the new server to bin/server.new and
#      the dashboard; nothing running is touched if either fails.
#   3. Takes a backup through the running server (POST /api/v1/backups).
#   4. Keeps the current binary as bin/server.prev, installs the new one and
#      restarts the launchd agent (or tells you to restart `make dev`).
#      An installation from before the app was called Gopher Capital is moved
#      to the new names first (scripts/rename-move.sh).
#   5. Waits for /api/v1/health; the server itself copies the database to
#      BACKUP_DIR/premigrate-*.db before applying any schema migration.
# rollback:
#   Restores bin/server.prev and restarts. If the upgrade migrated the
#   schema, the old binary refuses the newer database; restore the
#   pre-migration copy with `make restore-db FILE=...` (printed below).
#
# Works with macOS bash 3.2.
set -euo pipefail
cd "$(dirname "$0")/.."

val() {
  local v="${!1:-}"
  if [[ -z "$v" && -f .env ]]; then v="$(grep -E "^$1=" .env | tail -1 | cut -d= -f2- || true)"; fi
  printf '%s' "$v"
}
host="$(val APP_HOST)"; host="${host:-127.0.0.1}"
port="$(val APP_PORT)"; port="${port:-8080}"
api="http://$host:$port/api/v1"
label="com.gophercapital.server"
domain="gui/$(id -u)"

# Exists from the moment an upgrade that moves the installation to the new name
# swaps the binary until the server is back up (seen by that upgrade, or by the
# next one when the server took longer than restart waits).
unfinished="data/rename-unfinished"

running() { curl -fsS -m 3 "$api/health" >/dev/null 2>&1; }
agent_loaded() { [[ "$(uname -s)" == Darwin ]] && launchctl print "$domain/$label" >/dev/null 2>&1; }

restart() {
  if [[ "${1:-}" == started ]]; then
    : # the move to the new name has just installed and started the agent
  elif agent_loaded; then
    launchctl kickstart -k "$domain/$label"
  else
    echo "The launchd agent is not installed: restart the server yourself (make dev or make run-backend)."
    return 0
  fi
  for _ in $(seq 1 60); do
    if running; then
      echo "server is up: $(curl -fsS "$api/health")"
      return 0
    fi
    sleep 1
  done
  echo "error: the server did not come back within 60 s. See ~/Library/Logs/GopherCapital/server.err.log; 'make rollback' restores the previous binary." >&2
  return 1
}

start_moved() {
  ./scripts/rename-move.sh agents
  if agent_loaded; then restart started; else restart; fi
}

upgrade() {
  if running && [[ "${FORCE:-}" != 1 ]]; then
    rtoken="$(val API_TOKEN)"
    rauth=(); [[ -n "$rtoken" ]] && rauth=(-H "Authorization: Bearer $rtoken") # reads need it with API_READ_AUTH=true
    status="$(curl -fsS -m 5 ${rauth[@]+"${rauth[@]}"} "$api/simulation" || true)"
    positions="$(curl -fsS -m 5 ${rauth[@]+"${rauth[@]}"} "$api/positions" || true)"
    if printf '%s' "$status" | grep -q '"market_open":true' && printf '%s' "$positions" | grep -q '"symbol"'; then
      echo "refusing: the market is open and positions are open. Upgrade after the close, or FORCE=1 (positions are unmanaged while the server restarts)." >&2
      exit 1
    fi
  fi
  move=0
  if ./scripts/rename-move.sh needed; then
    ./scripts/rename-move.sh check
    move=1
  elif [[ -f "$unfinished" ]] && running; then
    rm -f data/rename-unfinished # the move did finish, and its server works
  fi
  echo "Running backend tests..."
  (cd backend && go vet ./... && go test ./...)
  echo "Building..."
  (cd backend && go build -o bin/server.new ./cmd/server)
  if [[ -d frontend/node_modules ]]; then
    (cd frontend && pnpm build)
  else
    echo "note: frontend/node_modules missing; dashboard not rebuilt (run make setup)"
  fi
  if running; then
    token="$(val API_TOKEN)"
    if [[ -n "$token" ]]; then
      echo "Backing up the database..."
      curl -fsS -X POST -H "Authorization: Bearer $token" "$api/backups" >/dev/null || echo "warning: backup through the API failed; the server still copies the database before any migration" >&2
    fi
  fi
  # After a move that stopped part-way, bin/server is already the new code and
  # server.prev the version to go back to: keep it.
  if [[ -f "$unfinished" && -x backend/bin/server.prev ]]; then
    echo "Finishing an earlier upgrade: backend/bin/server.prev is kept."
  elif [[ -x backend/bin/server ]]; then
    cp -p backend/bin/server backend/bin/server.prev
  fi
  if [[ $move == 1 ]]; then mkdir -p data && : >"$unfinished"; fi
  mv backend/bin/server.new backend/bin/server
  echo "Installed. Previous binary kept as backend/bin/server.prev."
  if [[ $move == 1 ]]; then
    ./scripts/rename-move.sh files
    start_moved
  else
    restart
  fi
  rm -f data/rename-unfinished
}

rollback() {
  [[ -x backend/bin/server.prev ]] || { echo "no backend/bin/server.prev to roll back to" >&2; exit 1; }
  moving=0
  if [[ -f "$unfinished" ]] && ./scripts/rename-move.sh needed; then
    # Half-moved. Finish the files before the old server goes back: unlike the
    # new one it would start on an empty database if its own is not there yet.
    # If this fails, the new server stays in place and refuses to do that.
    ./scripts/rename-move.sh files
    moving=1
  fi
  cp -p backend/bin/server backend/bin/server.failed 2>/dev/null || true
  # Swapped in with mv: a running program's file cannot be overwritten safely.
  cp -p backend/bin/server.prev backend/bin/server.new
  mv backend/bin/server.new backend/bin/server
  echo "Restored the previous binary (the failed one is backend/bin/server.failed)."
  dir="$(val BACKUP_DIR)"; dir="${dir:-./data/backups}"
  latest="$(ls -1 "$dir"/premigrate-*.db 2>/dev/null | sort | tail -1 || true)"
  if [[ -n "$latest" ]]; then
    echo "If the server now refuses a newer database schema, restore the copy taken before the upgrade:"
    echo "  make restore-db FILE=$latest"
  fi
  if [[ $moving == 1 ]]; then start_moved; else restart; fi
  rm -f data/rename-unfinished
}

case "${1:-}" in
upgrade) upgrade ;;
rollback) rollback ;;
*) echo "usage: $0 upgrade|rollback" >&2; exit 2 ;;
esac
