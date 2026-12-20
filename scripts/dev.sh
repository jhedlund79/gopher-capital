#!/usr/bin/env bash
# Run the backend API and the Vite dev server together. Ctrl-C stops both;
# if either one exits, the other is stopped too. Works with macOS bash 3.2.
set -u
cd "$(dirname "$0")/.."

./backend/bin/server &
backend=$!
(cd frontend && exec pnpm dev) &
frontend=$!

stop() {
  trap - INT TERM EXIT
  kill "$backend" "$frontend" 2>/dev/null
  wait "$backend" "$frontend" 2>/dev/null
}
trap 'stop; exit 130' INT TERM
trap stop EXIT

echo "dev: backend http://127.0.0.1:8080  frontend http://127.0.0.1:5173  (Ctrl-C stops both)"
while kill -0 "$backend" 2>/dev/null && kill -0 "$frontend" 2>/dev/null; do
  sleep 1
done
echo "dev: one process exited, stopping the other" >&2
exit 1
