#!/bin/bash
# Runs on throwaway hosted machines only. Creates a second local user and removes it again.
set -u; out=$1; here=$(cd "$(dirname "$0")" && pwd)
[ "${GITHUB_ACTIONS:-}" = true ] || { echo "hosted CI machines only"; exit 1; }
mkdir -p "$out"; r=$out/result.jsonl; : >"$r"; exec 2>"$out/stderr.txt"
say() { echo "step: $1"; }
put() { printf '{"k":"%s","v":%s}\n' "$1" "$2" >>"$r"; }   # v is JSON
str() { printf '"%s"' "$1"; }
b=lvb$RANDOM; S=/Users/Shared/lv; mkdir -p $S/Probe.app/Contents/MacOS; chmod 755 $S
P=$S/Probe.app/Contents/MacOS/lvprobe; O=$S/observe
cleanup() { sudo pkill -9 -x lvprobe; rm -f "$HOME/Documents/lv-private-sample.txt"; sudo sysadminctl -deleteUser $b; sudo rm -rf $S; echo "step: finished"; }
trap cleanup EXIT
say build
swiftc -O "$here/observe.swift" -o $O && swiftc -O "$here/probe.swift" -o $P || { put error '"build"'; exit 0; }
cat >$S/Probe.app/Contents/Info.plist <<X
<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>test.lv.probe</string><key>CFBundleExecutable</key><string>lvprobe</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleName</key><string>lvprobe</string></dict></plist>
X
codesign -s - --force $S/Probe.app; chmod -R a+rX $S
say accounts
pw=$(openssl rand -base64 24); echo "::add-mask::$pw"
sudo sysadminctl -addUser $b -password "$pw" -home /Users/$b; sudo createhomedir -c -u $b >/dev/null
put os "$(str "$(sw_vers -productVersion) $(sw_vers -buildVersion) $(uname -m)")"
put a_is_admin "$(dseditgroup -o checkmember -m "$(id -un)" admin >/dev/null && echo true || echo false)"
put b_is_admin "$(dseditgroup -o checkmember -m $b admin >/dev/null && echo true || echo false)"
put b_distinct "$([ "$(id -u $b)" != "$(id -u)" ] && echo true || echo false)"
put a_owns_console "$([ "$(stat -f %u /dev/console)" = "$(id -u)" ] && echo true || echo false)"
say files
ps1="$HOME/Documents/lv-private-sample.txt"; mkdir -p "$HOME/Documents"; echo "made-up private sample of A $(uuidgen)" >"$ps1"
put private_exists_for_a "$([ -s "$ps1" ] && echo true || echo false)"
m=$(cd / && sudo -u $b /bin/cat "$ps1" 2>&1 >/dev/null); rc=$?
case "$m" in *"Permission denied"*) m="permission denied";; *"No such file"*) m="not found";; *"not permitted"*) m="operation not permitted";; "") m=none;; *) m=other;; esac
put b_read_private "{\"rc\":$rc,\"reason\":\"$m\"}"
put a_documents_mode "$(str "$(stat -f %Lp "$HOME/Documents")")"; put a_home_mode "$(str "$(stat -f %Lp "$HOME")")"
w="/Users/$b/Documents/lv-work-sample.txt"; t="made-up work sample of B $(uuidgen)"
(cd / && echo "$t" | sudo -u $b /usr/bin/tee "$w" >/dev/null)
put b_read_work "$([ "$(cd / && sudo -u $b /bin/cat "$w")" = "$t" ] && echo true || echo false)"
obs() { $O --b $b --probe $P; }
lst() { $O --b $b --list $P; }
clk() { $O --b $b --click "$1" >/dev/null; sleep 1; }
newest() { pgrep -n -x lvprobe; }
for i in 1 2 3; do
  say "round $i"; sudo pkill -9 -x lvprobe; sleep 1
  put r$i.s1_exited_list "$(lst)"; put r$i.s1_foreground "$(obs)"
  open $S/Probe.app; sleep 3; a=$(pgrep -x lvprobe | head -1); clk "$a"; put r$i.known_a "${a:-0}"; put r$i.s2_open "$(obs)"
  [ $i = 1 ] && screencapture -x -t jpg "$out/s2-a-open.jpg"
  kill -USR1 "$a"; sleep 1; put r$i.s3_resident_list "$(lst)"; put r$i.s3_foreground "$(obs)"
  # Trap: B asks the system to open the app while A's copy is resident.
  (cd / && sudo -u $b /usr/bin/open $S/Probe.app >/dev/null 2>&1); put r$i.trap_open_rc $?; sleep 3; put r$i.trap_list "$(lst)"; put r$i.trap "$(obs)"
  # Control: B's own process, started from A's session. Needs root here; not claimed to be a supported route.
  (cd / && sudo -u $b -H $P >/dev/null 2>&1 &) ; sleep 5; put r$i.b_list "$(lst)"
  q=$(pgrep -u $b -x lvprobe | head -1); put r$i.known_b "${q:-0}"; [ -n "$q" ] && clk "$q"; put r$i.b_window "$(obs)"
  [ $i = 1 ] && screencapture -x -t jpg "$out/b-window.jpg" && sips -Z 640 -s formatOptions 35 "$out/b-window.jpg" >/dev/null
  put r$i.b_selfreport "$(cat /tmp/lvprobe-$q.json 2>/dev/null || echo null)"
  open -n $S/Probe.app; sleep 3; n=$(pgrep -n -u "$(id -u)" -x lvprobe); clk "$n"; put r$i.known_a_new "${n:-0}"; put r$i.a_new "$(obs)"
done
say routes
# Same question with no copy of A running, over the other ways to start a program as B.
for how in sudo asuser-a asuser-b open-new; do
  sudo pkill -9 -x lvprobe; sleep 1
  case $how in
    sudo) (cd / && sudo -u $b -H $P >/dev/null 2>&1 &);;
    asuser-a) (cd / && sudo launchctl asuser "$(id -u)" sudo -u $b -H $P >/dev/null 2>&1 &);;
    asuser-b) (cd / && sudo launchctl asuser "$(id -u $b)" sudo -u $b -H $P >/dev/null 2>&1 &);;
    open-new) (cd / && sudo -u $b -H /usr/bin/open -n $S/Probe.app >/dev/null 2>&1);;
  esac
  sleep 5; q=$(pgrep -x lvprobe | head -1); put route.$how.list "$(lst)"; put route.$how.selfreport "$(cat /tmp/lvprobe-${q:-0}.json 2>/dev/null || echo null)"; put route.$how.view "$(obs)"
done
put completed true
