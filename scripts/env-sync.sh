#!/usr/bin/env bash
# Adds settings from .env.example that are missing in .env (with their
# suggested values) and generates API_TOKEN if it is empty. Existing values
# are never changed, and no values are printed (only setting names).
# Keys whose example value is empty (API keys, model name) are not added.
set -euo pipefail
cd "$(dirname "$0")/.."
example=.env.example
env=.env

if [[ ! -f $env ]]; then
  cp "$example" "$env"
  echo "created .env from .env.example"
fi

# Before the move to the new app name (make upgrade), the suggested names for
# these two would point to a database and a Keychain entry that do not exist.
moving=0
if ./scripts/rename-move.sh needed; then moving=1; fi

added=()
while IFS= read -r line; do
  [[ $line =~ ^([A-Z][A-Z0-9_]*)=(.+)$ ]] || continue
  key=${BASH_REMATCH[1]}
  grep -qE "^[[:space:]]*(export[[:space:]]+)?${key}=" "$env" && continue
  if [[ $moving == 1 && ( $key == DATABASE_PATH || $key == LIVE_KEYCHAIN_SERVICE ) ]]; then continue; fi
  if [[ ${#added[@]} -eq 0 ]]; then
    printf '\n# Added by make env-sync on %s (suggested values from .env.example)\n' "$(date +%Y-%m-%d)" >>"$env"
  fi
  printf '%s\n' "$line" >>"$env"
  added+=("$key")
done <"$example"

if [[ ${#added[@]} -gt 0 ]]; then
  echo "added ${#added[@]} setting(s): ${added[*]}"
else
  echo "no missing settings"
fi

# API_TOKEN: generate if missing or empty.
current=$(grep -E '^[[:space:]]*(export[[:space:]]+)?API_TOKEN=' "$env" | tail -1 | sed -E 's/^[^=]*=//; s/^["'\'']//; s/["'\'']$//' || true)
if [[ -z $current ]]; then
  token=$(openssl rand -hex 32)
  if grep -qE '^[[:space:]]*(export[[:space:]]+)?API_TOKEN=' "$env"; then
    tmp=$(mktemp)
    awk -v t="$token" '/^[[:space:]]*(export[[:space:]]+)?API_TOKEN=/ { sub(/=.*/, "=" t) } { print }' "$env" >"$tmp"
    cat "$tmp" >"$env" && rm -f "$tmp"
  else
    printf 'API_TOKEN=%s\n' "$token" >>"$env"
  fi
  echo "generated a new API_TOKEN in .env (restart the backend to use it)"
else
  echo "API_TOKEN already set (left unchanged)"
fi
