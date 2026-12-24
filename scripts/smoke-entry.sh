#!/usr/bin/env bash
# Container entrypoint for the smoke target: fake printer + app + smoke.sh in one container.
set -euo pipefail
mkdir -p /run/dbus && dbus-daemon --system --fork && avahi-daemon -D --no-chroot --no-drop-root # ippeveprinter needs it
ippeveprinter -r off -p 8631 -f application/pdf "Smoke Printer" &
printery &
app=$!
for _ in $(seq 60); do (exec 3<>/dev/tcp/127.0.0.1/8631) 2>/dev/null && break; sleep 0.5; done
if [ "${SERVE_ONLY:-}" = 1 ]; then # for the browser test, which drives the app from outside
  wait "$app" # set -e passes on a crash's exit code
  exit 1      # the app must not stop on its own
fi
exec /smoke/scripts/smoke.sh http://127.0.0.1:8080 ipp://127.0.0.1:8631/ipp/print
