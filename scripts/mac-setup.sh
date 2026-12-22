#!/usr/bin/env bash
# Prepare this Mac to run Gopher Capital unattended, or check how ready it is.
#
# Usage: scripts/mac-setup.sh check|apply
#
#   check  (default) read-only report of power, login and update settings.
#   apply  changes the power settings below with sudo (asks for your
#          password) and prints the steps that need System Settings.
#
# What apply changes (all reversible with `sudo pmset -a <setting> <old>`):
#   sleep 0        the computer never sleeps on its own (display still can)
#   disksleep 0    disks stay spun up
#   autorestart 1  start again after a power failure
#   womp 1         wake for network access
#   powernap 0     no dark-wake cycles that freeze the app mid-session
# The launchd agent (make install-agents) also runs the server under
# caffeinate, which keeps the Mac awake while it runs.
#
# Works with macOS bash 3.2.
set -euo pipefail
cd "$(dirname "$0")/.."

mode="${1:-check}"
ok() { printf '  ok    %s\n' "$*"; }
bad() { printf '  TODO  %s\n' "$*"; todo=$((todo + 1)); }
todo=0

if [[ "$(uname -s)" != Darwin ]]; then
  echo "mac-setup only runs on macOS."
  exit 0
fi

pm() { pmset -g | awk -v k="$1" '$1 == k { print $2; exit }'; }

report() {
  echo "Power"
  [[ "$(pm sleep)" == 0 ]] && ok "system sleep is off" || bad "system sleep after $(pm sleep) min (run: make mac-setup APPLY=1)"
  [[ "$(pm autorestart)" == 1 ]] && ok "restarts after a power failure" || bad "does not restart after a power failure (run: make mac-setup APPLY=1)"
  [[ "$(pm powernap)" != 1 ]] && ok "Power Nap is off" || bad "Power Nap is on (run: make mac-setup APPLY=1)"

  echo "Login"
  if fdesetup status 2>/dev/null | grep -q "On"; then
    bad "FileVault is on: after a power failure the Mac waits at the unlock screen and the app cannot start. Plan for a UPS, or accept that a power cut stops trading until you log in (the heartbeat will tell you)."
  fi
  user="$(defaults read /Library/Preferences/com.apple.loginwindow autoLoginUser 2>/dev/null || true)"
  if [[ -n "$user" ]]; then
    ok "automatic login as $user (the launchd agent starts at login)"
  else
    bad "no automatic login: after a restart the app waits until you log in. System Settings > Users & Groups > Automatically log in as (not available with FileVault)"
  fi

  echo "Updates"
  auto="$(defaults read /Library/Preferences/com.apple.SoftwareUpdate AutomaticallyInstallMacOSUpdates 2>/dev/null || echo unknown)"
  if [[ "$auto" == 1 ]]; then
    bad "macOS installs updates automatically and may restart during market hours. System Settings > General > Software Update > Automatic updates: turn off 'Install macOS updates' and update on weekends"
  else
    ok "macOS updates are not installed automatically"
  fi

  echo "Gopher Capital"
  if launchctl print "gui/$(id -u)/com.gophercapital.server" >/dev/null 2>&1; then
    ok "launchd agent com.gophercapital.server is loaded (runs under caffeinate)"
  else
    bad "launchd agent not installed: make install-agents"
  fi
  env_val() { grep -E "^[[:space:]]*$1=" .env 2>/dev/null | tail -1 | sed -E 's/^[^=]*=//' || true; }
  [[ -n "$(env_val HEARTBEAT_URL)" ]] && ok "heartbeat (dead-man's switch) configured" || bad "HEARTBEAT_URL empty: nobody is told if the Mac or app dies (see .env.example)"
  [[ -n "$(env_val ALERTS_NTFY_TOPIC)" ]] && ok "phone alerts configured" || bad "ALERTS_NTFY_TOPIC empty: alerts stay on this Mac"
  [[ -n "$(env_val REMOTE_KILL_TOPIC)" ]] && ok "phone kill switch configured" || bad "REMOTE_KILL_TOPIC empty: no kill switch from your phone"
  if command -v sntp >/dev/null 2>&1; then
    off="$(sntp -t 3 time.apple.com 2>/dev/null | awk '{print $1; exit}' | tr -d '+')"
    if [[ -n "$off" ]] && awk -v o="$off" 'BEGIN { exit !(o < 2 && o > -2) }'; then
      ok "clock within 2 s of time.apple.com"
    elif [[ -n "$off" ]]; then
      bad "clock is off by ${off}s: System Settings > General > Date & Time > Set time and date automatically"
    fi
  fi
  echo
  if [[ $todo -eq 0 ]]; then echo "Ready to run unattended."; else echo "$todo item(s) to fix."; fi
}

case "$mode" in
check) report ;;
apply)
  echo "Changing power settings (sudo asks for your password)..."
  sudo pmset -a sleep 0 disksleep 0 autorestart 1 womp 1 powernap 0
  echo
  report
  ;;
*)
  echo "usage: $0 check|apply" >&2
  exit 2
  ;;
esac
