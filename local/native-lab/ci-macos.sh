#!/bin/bash
# Unattended macOS run on a disposable GitHub machine. Made-up user and files
# only, no Claude sign-in. Starting a program as B inside A's desktop with sudo
# is a control, not a supported way to do it: see README.md.
set -u
[ "${RUNNER_ENVIRONMENT:-}" = github-hosted ] || { echo 'Disposable hosted runner required'; exit 1; }
B="hvnb$RANDOM"; PW="Q7z$(uuidgen)"; ROOT=$(mktemp -d /private/tmp/havenlab.XXXX); chmod 755 "$ROOT"; mkdir shots
say() { n=$1; shift; printf 'CASE %s %s\n' "$(date +%M:%S) $n" "$(printf '%s' "$*" | tr '\n' ' ' | sed -E "s/$B/[B]/g; s#/Users/[^/ ]+#[home]#g" | cut -c1-900)" | tee -a cases.txt; }
echo "$(date +%T) started"
shot() { perl -e 'alarm 15; exec @ARGV' screencapture -x "shots/$1.png" 2>/dev/null || true; }
swiftc -O -o "$ROOT/macwin" mac/macwin.swift || exit 1
perl -e 'alarm 90; exec @ARGV' sudo sysadminctl -addUser "$B" -password "$PW" -home "/Users/$B" >/dev/null 2>&1; sudo createhomedir -c -u "$B" >/dev/null 2>&1
U=$(id -u "$B") || exit 1
mkdir "$ROOT/drop"; chmod 777 "$ROOT/drop"
asB() { sudo -n -u "$B" -H perl -e 'alarm 120; exec @ARGV' "$@"; }
look() { say "$1" "$(perl -e 'alarm 20; exec @ARGV' "$ROOT/macwin" look "$U" "$2" 2>&1)"; shot "$1"; }
stop() { sudo pkill -x Claude; sleep 3; sudo pkill -9 -x Claude; sleep 1; }
cleanup() { sudo pkill -x Claude; sudo pkill -x macwin; perl -e 'alarm 40; exec @ARGV' sudo sysadminctl -deleteUser "$B" >/dev/null 2>&1; rm -rf "$ROOT"; }
trap cleanup EXIT

say machine "$(sw_vers -productVersion) $(uname -m)"
say console "console user is A: $([ "$(stat -f %u /dev/console)" = "$(id -u)" ] && echo yes || echo no)"
say B-admin "$(dsmemberutil checkmembership -u "$U" -G admin)"
say B-gui-domain "$(launchctl print "gui/$U" 2>&1 | head -2)"

# Observer check with A's own window, then the same program as B.
"$ROOT/macwin" window 25 "$ROOT/drop/a.txt" & sleep 6; look control-A macwin; pkill -x macwin; sleep 2
asB "$ROOT/macwin" window 60 "$ROOT/drop/b.txt" >"$ROOT/b.log" 2>&1 & sleep 8
look control-B-sudo macwin
perl -e 'alarm 20; exec @ARGV' osascript -e 'tell application "System Events" to keystroke "lab42"' >"$ROOT/key.log" 2>&1; sleep 2
say control-B-typed "arrived=$(grep -q lab42 "$ROOT/drop/b.txt" 2>/dev/null && echo yes || echo no) $(cat "$ROOT/key.log")"
say control-B-log "$(tail -c 400 "$ROOT/b.log")"
sudo pkill -x macwin; sleep 2

# The documented ways to reach another user's login environment.
say asuser-B "$(perl -e 'alarm 30; exec @ARGV' sudo launchctl asuser "$U" sudo -u "$B" "$ROOT/macwin" window 6 "$ROOT/drop/c.txt" 2>&1; echo "exit $?")"
printf '<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>haven.lab</string><key>ProgramArguments</key><array><string>%s</string><string>window</string><string>20</string><string>%s</string></array><key>RunAtLoad</key><true/></dict></plist>' "$ROOT/macwin" "$ROOT/drop/d.txt" >"$ROOT/haven.lab.plist"
sudo chown "$B" "$ROOT/haven.lab.plist"
say bootstrap-gui-B "$(sudo launchctl bootstrap "gui/$U" "$ROOT/haven.lab.plist" 2>&1; echo "exit $?")"

# Files.
echo 'made-up private text' >"$HOME/Documents/haven-private.txt"; echo 'made-up work text' >"$ROOT/drop/work.txt"
say work-sample-B "$(asB cat "$ROOT/drop/work.txt" 2>&1)"
say private-sample-B "$(asB cat "$HOME/Documents/haven-private.txt" 2>&1)"
say private-sample-mode "$(stat -f %Sp "$HOME") $(stat -f %Sp "$HOME/Documents")"
rm -f "$HOME/Documents/haven-private.txt"

say brew-start; HOMEBREW_NO_AUTO_UPDATE=1 perl -e 'alarm 240; exec @ARGV' brew install --cask claude >"$ROOT/brew.log" 2>&1 || say brew "$(tail -3 "$ROOT/brew.log")"
APP=/Applications/Claude.app
[ -d "$APP" ] || exit 0
REQ='anchor apple generic and identifier "com.anthropic.claudefordesktop" and certificate leaf[subject.OU] = "Q6L2SF6YDW"'
say claude "version=$(defaults read "$APP/Contents/Info" CFBundleShortVersionString) signed=$(codesign --verify --deep --strict -R="$REQ" "$APP" >/dev/null 2>&1 && echo yes || echo no)"
open "$APP"; sleep 25; look claude-A-open Claude
say claude-new-request "$(perl -e 'alarm 40; exec @ARGV' "$ROOT/macwin" new "$APP" 2>&1)"; sleep 12; look claude-A-new-instance Claude
asB open "$APP" >"$ROOT/o.log" 2>&1; say claude-B-open-with-A "exit $? $(cat "$ROOT/o.log")"; sleep 12; look claude-B-open-with-A-look Claude
stop
asB open "$APP" >"$ROOT/o.log" 2>&1; say claude-B-open-alone "exit $? $(cat "$ROOT/o.log")"; sleep 20; look claude-B-open-alone-look Claude
stop
asB "$APP/Contents/MacOS/Claude" >"$ROOT/c.log" 2>&1 & sleep 30; look claude-B-sudo-direct Claude
say claude-B-sudo-log "$(tail -c 700 "$ROOT/c.log")"
stop; open "$APP"; sleep 20
asB "$APP/Contents/MacOS/Claude" >"$ROOT/c.log" 2>&1 & sleep 30; look claude-B-sudo-direct-A-open Claude
stop
