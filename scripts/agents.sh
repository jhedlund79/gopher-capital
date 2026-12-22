#!/usr/bin/env bash
# Install, remove or inspect the macOS launchd agents that start Gopher Capital
# at login:
#   com.gophercapital.server  backend + built dashboard (FRONTEND_DIR) on one port
#   com.gophercapital.ollama  `ollama serve` on 127.0.0.1:11434 (optional, see below)
#
# Usage: scripts/agents.sh install|uninstall|status
#
# Safe to run repeatedly. It never reads or changes .env (the server reads it
# itself). Logs go to ~/Library/Logs/GopherCapital.
#
# Environment:
#   OLLAMA_AGENT=auto|1|0   auto (default): install the Ollama agent only when
#                           ollama is installed and nothing else (brew services,
#                           Ollama.app) is already serving it.
#   APP_PORT                port shown/checked by `status` (default 8080).
#   LAUNCH_AGENTS_DIR, GOPHER_CAPITAL_LOG_DIR, AGENTS_DRY_RUN=1  for testing:
#                           other folders, and skip launchctl entirely.
# Works with macOS bash 3.2.
set -euo pipefail
# bash 5.2+ would treat & in a ${x//a/b} replacement as the match; keep it literal.
shopt -u patsub_replacement 2>/dev/null || true

cd "$(dirname "$0")/.."
repo="$(pwd -P)"
agents_dir="${LAUNCH_AGENTS_DIR:-$HOME/Library/LaunchAgents}"
log_dir="${GOPHER_CAPITAL_LOG_DIR:-$HOME/Library/Logs/GopherCapital}"
dry="${AGENTS_DRY_RUN:-0}"
port="${APP_PORT:-8080}"
domain="gui/$(id -u)"
server_label="com.gophercapital.server"
ollama_label="com.gophercapital.ollama"

# From before the app was called Gopher Capital; make upgrade replaces them.
old_labels="com.microtrader.server com.microtrader.ollama"

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

xml_escape() {
  local s="$1"
  s="${s//&/&amp;}"
  s="${s//</&lt;}"
  s="${s//>/&gt;}"
  printf '%s' "$s"
}

# render TEMPLATE OUT: fill @REPO@, @LOG_DIR@ and @OLLAMA_BIN@.
render() {
  local content repo_x log_x bin_x
  content="$(cat "$1")"
  repo_x="$(xml_escape "$repo")"
  log_x="$(xml_escape "$log_dir")"
  bin_x="$(xml_escape "${ollama_bin:-}")"
  content="${content//@REPO@/$repo_x}"
  content="${content//@LOG_DIR@/$log_x}"
  content="${content//@OLLAMA_BIN@/$bin_x}"
  printf '%s\n' "$content" >"$2"
  if command -v plutil >/dev/null 2>&1; then
    plutil -lint -s "$2" || die "generated $2 is not a valid plist"
  fi
}

is_loaded() { [[ "$dry" != 1 ]] && launchctl print "$domain/$1" >/dev/null 2>&1; }

unload() {
  local label="$1"
  is_loaded "$label" || return 0
  launchctl bootout "$domain/$label" 2>/dev/null || true
  for _ in 1 2 3 4 5 6 7 8 9 10; do # bootout finishes asynchronously
    is_loaded "$label" || return 0
    sleep 0.5
  done
  warn "$label is still loaded after bootout"
}

# install_agent LABEL: render, copy if changed, (re)load.
install_agent() {
  local label="$1" tmp dest
  dest="$agents_dir/$label.plist"
  tmp="$(mktemp "${TMPDIR:-/tmp}/$label.XXXXXX")"
  render "scripts/launchd/$label.plist.in" "$tmp"
  if [[ -f "$dest" ]] && cmp -s "$tmp" "$dest"; then
    rm -f "$tmp"
    say "  $label: plist unchanged"
  else
    mv "$tmp" "$dest"
    chmod 644 "$dest"
    say "  $label: wrote $dest"
  fi
  [[ "$dry" == 1 ]] && return 0
  unload "$label"
  launchctl enable "$domain/$label" 2>/dev/null || true
  launchctl bootstrap "$domain" "$dest" || die "launchctl bootstrap $label failed (see $log_dir)"
  say "  $label: loaded (starts now and at every login)"
}

find_ollama() {
  local c
  for c in "$(command -v ollama 2>/dev/null || true)" /opt/homebrew/bin/ollama /usr/local/bin/ollama; do
    if [[ -n "$c" && -x "$c" ]]; then
      printf '%s' "$c"
      return 0
    fi
  done
  return 1
}

ollama_answers() { curl -fsS --max-time 2 http://127.0.0.1:11434/api/version >/dev/null 2>&1; }

want_ollama_agent() {
  case "${OLLAMA_AGENT:-auto}" in
    0 | false | no) return 1 ;;
    1 | true | yes) return 0 ;;
  esac
  # auto: refresh our own agent; otherwise do not fight another Ollama.
  [[ -f "$agents_dir/$ollama_label.plist" ]] && return 0
  if ollama_answers; then
    say "  $ollama_label: skipped, Ollama is already running (brew services or Ollama.app). OLLAMA_AGENT=1 forces it."
    return 1
  fi
  return 0
}

cmd_install() {
  if [[ "$dry" != 1 && "$(uname -s)" != Darwin ]]; then
    die "launchd agents are macOS only"
  fi
  if [[ "${RENAME_MOVE:-}" != 1 ]] && ./scripts/rename-move.sh needed; then
    die "this installation still uses the app's old name; run: make upgrade"
  fi
  [[ -x backend/bin/server ]] || die "backend/bin/server is missing; run: make build"
  [[ -f frontend/dist/index.html ]] || die "frontend/dist is missing; run: make build"
  [[ -f .env ]] || warn ".env not found; run: make setup (the server will start with defaults)"
  mkdir -p "$agents_dir" "$log_dir"
  say "Installing launchd agents (logs: $log_dir)"
  install_agent "$server_label"
  if want_ollama_agent; then
    if ollama_bin="$(find_ollama)"; then
      install_agent "$ollama_label"
    else
      say "  $ollama_label: skipped, ollama not found. Install it with: brew install ollama"
    fi
  fi
  say ""
  say "Dashboard: http://127.0.0.1:$port  (check with: make agents-status)"
  say "Stop with: make uninstall-agents. Stop it before 'make dev', which needs the same port."
}

cmd_uninstall() {
  local label
  for label in "$server_label" "$ollama_label" $old_labels; do
    case " $old_labels " in *" $label "*) [[ -f "$agents_dir/$label.plist" ]] || continue ;; esac
    unload "$label"
    if [[ -f "$agents_dir/$label.plist" ]]; then
      rm -f "$agents_dir/$label.plist"
      say "  $label: removed"
    else
      say "  $label: not installed"
    fi
  done
  say "Logs are kept in $log_dir"
}

agent_state() {
  local label="$1" info state pid
  if [[ ! -f "$agents_dir/$label.plist" ]]; then
    say "  $label: not installed"
    return 0
  fi
  if [[ "$dry" == 1 ]]; then
    say "  $label: installed (dry run, launchctl not queried)"
    return 0
  fi
  if ! info="$(launchctl print "$domain/$label" 2>/dev/null)"; then
    say "  $label: installed but not loaded (run: make install-agents)"
    return 0
  fi
  state="$(printf '%s\n' "$info" | awk -F' = ' '/^\tstate = /{print $2; exit}')"
  pid="$(printf '%s\n' "$info" | awk -F' = ' '/^\tpid = /{print $2; exit}')"
  say "  $label: loaded, state=${state:-unknown}${pid:+, pid=$pid}"
}

cmd_status() {
  say "launchd agents:"
  agent_state "$server_label"
  agent_state "$ollama_label"
  local label
  for label in $old_labels; do
    [[ -f "$agents_dir/$label.plist" ]] || continue
    agent_state "$label"
    say "    (old name; make upgrade replaces it)"
  done
  say "services:"
  if curl -fsS --max-time 3 "http://127.0.0.1:$port/api/v1/health" >/dev/null 2>&1; then
    say "  backend:  up at http://127.0.0.1:$port"
  else
    say "  backend:  not answering on 127.0.0.1:$port"
  fi
  if ollama_answers; then
    say "  ollama:   up at http://127.0.0.1:11434"
  else
    say "  ollama:   not answering on 127.0.0.1:11434"
  fi
  say "logs: $log_dir"
}

case "${1:-}" in
  install) cmd_install ;;
  uninstall) cmd_uninstall ;;
  status) cmd_status ;;
  *) die "usage: scripts/agents.sh install|uninstall|status" ;;
esac
