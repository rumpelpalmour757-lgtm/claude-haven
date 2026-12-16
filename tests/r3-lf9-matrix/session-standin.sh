#!/bin/bash
# Stand-in for the session program that linux-account-desktop.sh hands its
# unit (the unit emulator saves the product's program as session-program.txt).
# It makes the same runtime files with the same commands and modes as the
# product's session, in the same order (product lines quoted in comments), so
# the runtime folder holds a real display key, a real viewer password, a real
# Xtigervnc socket, a real session bus address and the version's real file
# broker. It runs no Claude Desktop, openbox, keyring or settings daemon.
# Arguments as the product's program: BASE CODE PROFILE ACTION SUBJECT.
set -euo pipefail
umask 077
base=$1
code=$2
export HOME="$base/home" XDG_RUNTIME_DIR="$RUNTIME_DIRECTORY"
unset RUNTIME_DIRECTORY INVOCATION_ID
mkdir -p "$HOME"
rm -f "$XDG_RUNTIME_DIR/stopping"
# export XAUTHORITY="$XDG_RUNTIME_DIR/Xauthority"; touch; cookie=$(mcookie); xauth -f ... add :0 . "$cookie"
export XAUTHORITY="$XDG_RUNTIME_DIR/Xauthority"
touch "$XAUTHORITY"
cookie=$(mcookie)
xauth -f "$XAUTHORITY" add :0 . "$cookie"
# od -An -N4 -tx1 /dev/urandom | tr -d ' \n' > "$XDG_RUNTIME_DIR/password"
od -An -N4 -tx1 /dev/urandom | tr -d ' \n' > "$XDG_RUNTIME_DIR/password"
# tigervncpasswd -f < "$XDG_RUNTIME_DIR/password" > "$XDG_RUNTIME_DIR/vnc-password"
tigervncpasswd -f < "$XDG_RUNTIME_DIR/password" > "$XDG_RUNTIME_DIR/vnc-password"
printf '2\n' > "$XDG_RUNTIME_DIR/display-scale"
# Xtigervnc -displayfd 3 3>"$XDG_RUNTIME_DIR/display" ... -rfbunixpath "$XDG_RUNTIME_DIR/vnc.sock" -rfbunixmode 0600 -auth "$XAUTHORITY" -nolisten tcp -SecurityTypes VncAuth -PasswordFile ...
Xtigervnc -displayfd 3 3>"$XDG_RUNTIME_DIR/display" -geometry 640x400 -depth 24 -rfbport -1 -rfbunixpath "$XDG_RUNTIME_DIR/vnc.sock" -rfbunixmode 0600 -auth "$XAUTHORITY" -nolisten tcp -SecurityTypes VncAuth -PasswordFile "$XDG_RUNTIME_DIR/vnc-password" >/dev/null 2>&1 &
for _ in {1..100}; do test -s "$XDG_RUNTIME_DIR/display" && break; sleep .05; done
export DISPLAY=":$(cat "$XDG_RUNTIME_DIR/display")"
xauth -f "$XAUTHORITY" add "$DISPLAY" . "$cookie"
# printf '%s' "$DBUS_SESSION_BUS_ADDRESS" > "$XDG_RUNTIME_DIR/bus-address"
if [ -n "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then
  printf '%s' "$DBUS_SESSION_BUS_ADDRESS" > "$XDG_RUNTIME_DIR/bus-address"
fi
# mkfifo "$XDG_RUNTIME_DIR/unlock"; gnome-keyring-daemon --unlock ... < unlock; rm unlock
mkfifo "$XDG_RUNTIME_DIR/unlock"
cat < "$XDG_RUNTIME_DIR/unlock" > /dev/null
rm "$XDG_RUNTIME_DIR/unlock"
# /usr/local/libexec/desktop-files & ... test -S "$XDG_RUNTIME_DIR/files.sock"
# (the version's FileServer, Handler and Broker, as main() sets them up)
python3 "$R3LF9_HARNESS/files-cgroup-server-v2.py" "$R3LF9_FILES" "$XDG_RUNTIME_DIR/files.sock" "$R3LF9_STATE/files" >/dev/null 2>&1 &
files_pid=$!
for _ in {1..100}; do
  kill -0 "$files_pid"
  if [[ -S "$XDG_RUNTIME_DIR/files.sock" ]]; then break; fi
  sleep .1
done
test -S "$XDG_RUNTIME_DIR/files.sock"
# Fictional identity record, as desktop-identity.py would keep it.
printf '{"fictional_profile":"%s"}\n' "$code" > "$XDG_RUNTIME_DIR/account.json"
printf '%s\n' "$$" > "$XDG_RUNTIME_DIR/app-pid"
: > "$R3LF9_STATE/ready"
# Stand-in for the app keeping its own data files open while it runs, as
# Claude Desktop (Electron) keeps its profile databases open. One fictional
# file under the profile's home; the /proc/<pid>/fd check looks for it.
mkdir -p "$HOME/.config/Claude"
printf 'fictional-app-data %s\n' "$code" > "$HOME/.config/Claude/r3-fictional-app-data"
exec 9<"$HOME/.config/Claude/r3-fictional-app-data"
while :; do sleep 3600; done
