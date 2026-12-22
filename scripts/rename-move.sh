#!/usr/bin/env bash
# One-time move from the app's old name (MicroTrader AI) to Gopher Capital on
# a computer that already runs it. `make upgrade` calls this; you do not need
# to run it yourself.
#
# Usage: scripts/rename-move.sh needed   exit 0 when something is left to move
#        scripts/rename-move.sh check    exit 1 when the move would not be safe
#        scripts/rename-move.sh files    stop the server and move everything but the agents
#        scripts/rename-move.sh agents   replace the old agents with the new ones, which start
#        scripts/rename-move.sh run      files, then agents
#
# What it moves (each step is skipped when done, so it can be run again after
# a failure):
#   - .env: the names inside DATABASE_PATH, LIVE_KEYCHAIN_SERVICE and
#     BACKUP_OFFSITE_DIR (a copy of the file goes to data/env-before-rename)
#   - the database, its -wal and -shm files, and the backups' file names
#   - the offsite backup folder and the log folder
#   - the launchd agents: the old ones are removed, the new ones installed
# What it leaves: live Alpaca keys already in the Keychain. This script does
# not read or copy them; .env keeps pointing to the entry they are in.
#
# Environment, for testing (see scripts/agents.sh): LAUNCH_AGENTS_DIR,
# GOPHER_CAPITAL_LOG_DIR, OLD_LOG_DIR, AGENTS_DRY_RUN=1.
# Works with macOS bash 3.2.
set -euo pipefail
cd "$(dirname "$0")/.."

agents_dir="${LAUNCH_AGENTS_DIR:-$HOME/Library/LaunchAgents}"
old_logs="${OLD_LOG_DIR:-$HOME/Library/Logs/MicroTrader}"
new_logs="${GOPHER_CAPITAL_LOG_DIR:-$HOME/Library/Logs/GopherCapital}"
old_server="com.microtrader.server"
old_ollama="com.microtrader.ollama"
old_keychain="microtrader-alpaca-live"
new_keychain="gopher-capital-alpaca-live"
dry="${AGENTS_DRY_RUN:-0}"
domain="gui/$(id -u)"

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# env_val KEY: the value in .env, without quotes or a trailing comment.
env_val() {
  [[ -f .env ]] || return 0
  grep -E "^[[:space:]]*(export[[:space:]]+)?$1=" .env | tail -1 |
    sed -E 's/^[^=]*=[[:space:]]*//; s/[[:space:]]+#.*$//; s/[[:space:]]+$//; s/^"(.*)"$/\1/; s/^'\''(.*)'\''$/\1/' || true
}

# env_replace KEY OLD NEW: replace the last OLD in KEY's lines; other lines stay as they are.
env_replace() {
  local tmp
  tmp="$(mktemp "${TMPDIR:-/tmp}/env.XXXXXX")" # created with mode 600
  K="$1" OLD="$2" NEW="$3" awk '
    BEGIN { k = ENVIRON["K"]; old = ENVIRON["OLD"]; new = ENVIRON["NEW"]; n = length(old) }
    $0 ~ ("^[[:space:]]*(export[[:space:]]+)?" k "=") {
      for (i = length($0) - n + 1; i > 0; i--)
        if (substr($0, i, n) == old) { $0 = substr($0, 1, i - 1) new substr($0, i + n); break }
    }
    { print }' .env >"$tmp"
  cat "$tmp" >.env # keeps the file's own permissions
  rm -f "${tmp:?}"
}

env_append() {
  [[ -z "$(tail -c1 .env)" ]] || printf '\n' >>.env
  printf '%s=%s\n' "$1" "$2" >>.env
}

db_set="$(env_val DATABASE_PATH)"
db="${db_set:-./data/microtrader.db}"
case "$db" in
  microtrader.db | */microtrader.db) old_db="$db" new_db="${db%microtrader.db}gopher-capital.db" ;;
  gopher-capital.db | */gopher-capital.db) old_db="${db%gopher-capital.db}microtrader.db" new_db="$db" ;;
  *) old_db="" new_db="$db" ;; # a name of the owner's own: leave it
esac

has_agent() { [[ -f "$agents_dir/$1.plist" ]]; }

needed() {
  has_agent "$old_server" || has_agent "$old_ollama" || { [[ -n "$old_db" && -f "$old_db" ]]; }
}

check() {
  if [[ -n "${DATABASE_PATH:-}" ]]; then
    die "DATABASE_PATH is set in this terminal; unset it and set it in .env, so the move uses the same database as the server"
  fi
  if [[ -n "$old_db" && -f "$old_db" && -e "$new_db" ]]; then
    die "both $old_db and $new_db exist. Nothing was moved. Find out which one holds your data (the other is probably new and empty) and move the other one away."
  fi
}

server_answers() {
  local host port
  host="$(env_val APP_HOST)"
  port="$(env_val APP_PORT)"
  curl -fsS -m 2 "http://${host:-127.0.0.1}:${port:-8080}/api/v1/health" >/dev/null 2>&1
}

unload() {
  [[ "$dry" == 1 ]] && return 0
  [[ "$(uname -s)" == Darwin ]] || return 0
  launchctl print "$domain/$1" >/dev/null 2>&1 || return 0
  launchctl bootout "$domain/$1" 2>/dev/null || true
  for _ in $(seq 1 60); do # the server gets time to finish and close the database
    launchctl print "$domain/$1" >/dev/null 2>&1 || return 0
    sleep 0.5
  done
  die "$1 did not stop. Run make upgrade again."
}

rename_backups() { # DIR
  local f to n=0
  [[ -d "$1" ]] || return 0
  for f in "$1"/microtrader-*.db; do
    [[ -f "$f" ]] || continue
    to="$1/gopher-capital-${f##*/microtrader-}"
    if [[ -e "$to" ]] || ! mv "$f" "$to"; then
      warn "could not rename $f; it is still a good backup"
      continue
    fi
    n=$((n + 1))
  done
  [[ $n == 0 ]] || say "  $n backup(s) renamed in $1"
}

move_env() {
  local cur stamp
  [[ -f .env ]] || return 0
  mkdir -p data
  stamp="$(date -u +%Y%m%d-%H%M%S)"
  (umask 077 && cp .env "data/env-before-rename-$stamp")
  if [[ -z "$db_set" ]]; then
    # Written out even though it is the default, so an older binary (make
    # rollback) finds the database too.
    env_append DATABASE_PATH "$new_db"
  elif [[ "$db" == "$old_db" ]]; then
    env_replace DATABASE_PATH microtrader.db gopher-capital.db
  fi
  cur="$(env_val LIVE_KEYCHAIN_SERVICE)"
  if [[ -z "$cur" || "$cur" == "$old_keychain" ]]; then
    if command -v security >/dev/null 2>&1 && security find-generic-password -s "$old_keychain" >/dev/null 2>&1; then
      [[ -n "$cur" ]] || env_append LIVE_KEYCHAIN_SERVICE "$old_keychain"
      say "  Keychain: the live keys stay in \"$old_keychain\" and keep working"
    elif [[ -z "$cur" ]]; then
      env_append LIVE_KEYCHAIN_SERVICE "$new_keychain"
    else
      env_replace LIVE_KEYCHAIN_SERVICE "$old_keychain" "$new_keychain"
    fi
  fi
  say "  .env: names updated (previous copy: data/env-before-rename-$stamp)"
}

move_db() {
  local s
  [[ -n "$old_db" && -f "$old_db" ]] || return 0
  # SQLite finds the -wal file by name: move it first, so the database is
  # never at its new name without it.
  for s in -wal -shm ""; do
    [[ ! -f "$old_db$s" ]] || mv "$old_db$s" "$new_db$s"
  done
  say "  database: $new_db"
}

move_backups() {
  local dir off off_new
  dir="$(env_val BACKUP_DIR)"
  rename_backups "${dir:-./data/backups}"
  off="$(env_val BACKUP_OFFSITE_DIR)"
  off="${off%/}"
  if [[ "${off##*/}" == MicroTrader ]]; then
    off_new="${off%MicroTrader}GopherCapital"
    if [[ ! -d "$off" && -d "$off_new" ]] || { [[ -d "$off" && ! -e "$off_new" ]] && mv "$off" "$off_new"; }; then
      env_replace BACKUP_OFFSITE_DIR MicroTrader GopherCapital
      say "  offsite backups: $off_new"
      off="$off_new"
    else
      warn "the offsite backup folder stays $off (could not move it to $off_new)"
    fi
  fi
  [[ -z "$off" ]] || rename_backups "$off"
}

move_logs() {
  [[ -d "$old_logs" ]] || return 0
  if [[ ! -e "$new_logs" ]] && mv "$old_logs" "$new_logs"; then
    say "  logs: $new_logs"
  else
    warn "logs from before the move stay in $old_logs"
  fi
}

files() {
  check
  say "Moving this installation to the name Gopher Capital:"
  unload "$old_server"
  unload com.gophercapital.server # loaded already if an earlier try stopped after that
  if server_answers; then
    die "the server is still running; nothing was moved. Stop it (Ctrl-C in make dev) and run make upgrade again."
  fi
  unload "$old_ollama" # it writes to the log folder
  move_env
  move_db
  move_backups
  move_logs
}

agents() {
  local had_server=0 had_ollama=0
  ! has_agent "$old_server" || had_server=1
  ! has_agent "$old_ollama" || had_ollama=1
  if [[ $had_server == 1 || $had_ollama == 1 ]]; then
    RENAME_MOVE=1 OLLAMA_AGENT=$had_ollama ./scripts/agents.sh install
  fi
  # Last, so that a failure above leaves a sign that the move is not finished.
  rm -f "${agents_dir:?}/com.microtrader.server.plist" "${agents_dir:?}/com.microtrader.ollama.plist"
  say "Move finished."
}

case "${1:-}" in
  needed) needed ;;
  check) check ;;
  files) files ;;
  agents) agents ;;
  run)
    files
    agents
    ;;
  *) echo "usage: $0 needed|check|files|agents|run" >&2; exit 2 ;;
esac
