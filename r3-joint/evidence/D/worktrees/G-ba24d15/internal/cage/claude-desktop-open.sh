#!/usr/bin/env bash
set -euo pipefail
if [ "$#" -eq 1 ] && [ "$1" = "--stdin" ]; then
  url=""
  IFS= read -r -n 8193 url || true
  if IFS= read -r -n 1 _; then exit 2; fi
  case "$url" in *$'\r'*) exit 2;; esac
elif [ "$#" -eq 1 ]; then
  url=$1
else
  exit 2
fi
test -n "$url"
test "${#url}" -le 8192
case "$url" in <wsl-user>://*) ;; *) exit 2;; esac
systemctl is-active --quiet desktop-session.service || exit 1
export DISPLAY=:78 XAUTHORITY=/run/desktop-session/Xauthority XDG_RUNTIME_DIR=/run/desktop-session
export DBUS_SESSION_BUS_ADDRESS="$(cat /run/desktop-session/bus-address)"
exec /usr/bin/<wsl-user>-desktop "$url"
