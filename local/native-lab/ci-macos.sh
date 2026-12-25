#!/bin/bash
# Unattended macOS run on a disposable GitHub machine. Made-up user and files
# only, no Claude sign-in. Starting a program as B inside A's desktop with sudo
# is a control, not a supported way to do it: see README.md.
set -u
[ "${RUNNER_ENVIRONMENT:-}" = github-hosted ] || { echo 'Disposable hosted runner required'; exit 1; }
B="hvnb$RANDOM"; PW="Q7z$(uuidgen)"; ROOT=$(mktemp -d /private/tmp/havenlab.XXXX); chmod 755 "$ROOT"; mkdir shots
say() { n=$1; shift; printf 'CASE %s %s\n' "$(date +%M:%S) $n" "$(printf '%s' "$*" | tr '\n' ' ' | sed -E "s/$B/[B]/g; s/\\[[0-9]+:[0-9]+\\]/[pid]/g; s/line [0-9]+: +[0-9]+ /line: /g; s/$U/[uid]/g; s#/Users/[^/ ]+#[home]#g" | cut -c1-900)" | tee -a cases.txt; }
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
key() { perl -e 'alarm 20; exec @ARGV' osascript -e 'tell application "System Events" to keystroke "lab42"' >"$ROOT/key.log" 2>&1; sleep 2; }
"$ROOT/macwin" window 25 "$ROOT/drop/a.txt" & sleep 6; look control-A macwin; key; say control-A-typed "arrived=$(grep -q lab42 "$ROOT/drop/a.txt" && echo yes || echo no)"; pkill -x macwin; sleep 2
asB "$ROOT/macwin" window 75 "$ROOT/drop/b.txt" >"$ROOT/b.log" 2>&1 &
for t in 1 2 3; do sleep 9; look "control-B-sudo-$t" macwin; done
"$ROOT/macwin" click "$U" macwin >"$ROOT/click.log" 2>&1; say control-B-click "$(cat "$ROOT/click.log")"
key
say control-B-typed "arrived=$(grep -q lab42 "$ROOT/drop/b.txt" 2>/dev/null && echo yes || echo no) $(cat "$ROOT/key.log")"
look control-B-after-typing macwin
say control-B-crash "$(grep -c 'Trace/BPT\|Abort' "$ROOT/b.log") $(jobs -l | grep -c 'Trace')"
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

APP=/Applications/Claude.app
URL=$(curl -s -m 20 https://formulae.brew.sh/api/cask/claude.json | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["url"])')
case "$URL" in https://downloads.claude.ai/releases/darwin/*.zip) ;; *) say claude-download "official address not found"; exit 1;; esac
curl -sSf -m 200 -o "$ROOT/claude.zip" "$URL" && ditto -xk "$ROOT/claude.zip" "$ROOT/app" && ditto "$ROOT/app/Claude.app" "$APP"
[ -d "$APP" ] || { say claude-not-run "no app installed"; exit 1; }
REQ='anchor apple generic and identifier "com.anthropic.claudefordesktop" and certificate leaf[subject.OU] = "Q6L2SF6YDW"'
say claude "version=$(defaults read "$APP/Contents/Info" CFBundleShortVersionString) signed=$(codesign --verify --deep --strict -R="$REQ" "$APP" >/dev/null 2>&1 && echo yes || echo no)"
perl -e 'alarm 30; exec @ARGV' open "$APP"; sleep 25; look claude-A-open Claude
say claude-new-request "$(perl -e 'alarm 40; exec @ARGV' "$ROOT/macwin" new "$APP" 2>&1)"; sleep 12; look claude-A-new-instance Claude
asB open "$APP" >"$ROOT/o.log" 2>&1; say claude-B-open-with-A "exit $? $(cat "$ROOT/o.log")"; sleep 12; look claude-B-open-with-A-look Claude
stop
asB open "$APP" >"$ROOT/o.log" 2>&1; say claude-B-open-alone "exit $? $(cat "$ROOT/o.log")"; sleep 20; look claude-B-open-alone-look Claude
stop
asB "$APP/Contents/MacOS/Claude" >"$ROOT/c.log" 2>&1 & sleep 20; look claude-B-sudo-direct Claude; sleep 15; look claude-B-sudo-direct-2 Claude
say claude-B-sudo-log "lines=$(wc -l <"$ROOT/c.log") crash=$(grep -cE 'Trace/BPT|Abort|FATAL' "$ROOT/c.log")"
stop
# B never signed in here, so it has no keychain. Give it an empty one and look again.
KP=$(uuidgen); asB security create-keychain -p "$KP" login.keychain >/dev/null 2>&1; asB security default-keychain -s login.keychain >/dev/null 2>&1; asB security unlock-keychain -p "$KP" login.keychain >/dev/null 2>&1
asB "$APP/Contents/MacOS/Claude" >"$ROOT/c.log" 2>&1 & sleep 20; look claude-B-sudo-with-keychain Claude; sleep 12; look claude-B-sudo-with-keychain-2 Claude
"$ROOT/macwin" click "$U" Claude >"$ROOT/click.log" 2>&1; say claude-B-sudo-click "$(cat "$ROOT/click.log")"
stop; perl -e 'alarm 30; exec @ARGV' open "$APP"; sleep 20
asB "$APP/Contents/MacOS/Claude" >"$ROOT/c.log" 2>&1 & sleep 20; look claude-B-sudo-direct-A-open Claude; sleep 15; look claude-B-sudo-direct-A-open-2 Claude
stop
