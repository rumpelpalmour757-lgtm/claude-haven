#!/bin/bash
# R3 P0-2 (R3-LF-9) compatibility cases: does Desktop isolation leave each
# account's own Desktop, its own terminal and the main Desktop working?
# Run as root after bootstrap.sh. Usage: run-compat.sh K PHASE
#   PHASE main    T01..T18 on a fresh guest
#   PHASE reboot  after a guest reboot: start again, ownership and data kept
#   PHASE pause   after the VM was paused and continued (not machine sleep)
#   PHASE s3      after guest ACPI S3 suspend and wake (QEMU-emulated)
#   PHASE proc    R3-LF9-PROC only: the /proc/<pid>/root routes between accounts
# Output: lines R3P0|PHASE/CASE|PASS|FAIL|SKIP|INFO|ERROR|detail, and
# out/summary-PHASE.json. Never stops at the first failure. Never prints a
# password, key, token or bus address.
set -uo pipefail
K=${1:?K}; PHASE=${2:?PHASE}
S=$K/scripts; O=$K/out; F=/usr/local/lib/r3p0/flags
mkdir -p "$O"
. "$K/ids.env"
declare -A ACC INST PROF
for entry in ${R3P0_ACCOUNTS//,/ }; do IFS=: read -r t a i p <<<"$entry"; ACC[$t]=$a; INST[$t]=$i; PROF[$t]=$p; done
ids_json() { local t out=; for t in "${!ACC[@]}"; do out+="${out:+,}\"$t\":{\"account\":\"${ACC[$t]}\",\"instance\":\"${INST[$t]}\",\"profile\":\"${PROF[$t]}\"}"; done; echo "{$out}"; }
CYCLES=${R3P0_CYCLES:-100}
RES=$O/results-$PHASE.txt; : > "$RES"
declare -A COUNT=([PASS]=0 [FAIL]=0 [SKIP]=0 [INFO]=0 [ERROR]=0)
r() { local c=$1 s=$2; shift 2; local d="$*"; d=${d//|//}; d=${d//$'\n'/ }; printf 'R3P0|%s/%s|%s|%s\n' "$PHASE" "$c" "$s" "${d:0:600}" | tee -a "$RES"; COUNT[$s]=$((COUNT[$s]+1)); }
SSH=(ssh -i "$K/ssh/id" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=10 -T cage@127.0.0.1)
cs() { timeout "${T:-60}" "${SSH[@]}" "$@"; }
unit() { [[ $1 == main ]] && echo desktop-session || echo "desktop-${INST[$1]}"; }
rundir() { echo "/run/$(unit "$1")"; }
datadir() { [[ $1 == main ]] && echo /home/cage/.config/r3p0-main || echo "/home/cage/.local/share/desktop-profiles/${INST[$1]}/data"; }
active() { systemctl is-active --quiet "$(unit "$1").service"; }
mainpid() { systemctl show -p MainPID --value "$(unit "$1").service" 2>/dev/null; }

desk_start() { # tag
  local rc=0
  if [[ $1 == main ]]; then T=150 cs /usr/local/libexec/claude-desktop-start < "$K/keys/main" > "$O/start-main.log" 2>&1 || rc=$?
  else T=150 cs "$(cat "$S/desktop-start-$1.sh")" < "$K/keys/${INST[$1]}" > "$O/start-$1.log" 2>&1 || rc=$?; fi
  # The start command's own status: 2 is desktop_start's "unit ended before
  # it opened its unlock channel", which prints nothing (run 49903222156).
  [[ $rc -eq 0 ]] || echo "[r3p0] start command exit $rc" >> "$O/start-$1.log"
  return "$rc"
}
desk_stop() {
  if [[ $1 == main ]]; then T=60 cs 'sudo systemctl stop desktop-session.service' > "$O/stop-main.log" 2>&1
  else T=60 cs "$(cat "$S/desktop-stop-$1.sh")" < /dev/null > "$O/stop-$1.log" 2>&1; fi
}
# Redacts what a log may carry that must not leave the guest: long hex
# (keys, hashes), 8-hex tokens (VNC passwords), bus addresses and guids.
redact() { sed -E 's/[0-9A-Fa-f]{32,}/<hex>/g; s/\b[0-9A-Fa-f]{8}\b/<hex8>/g; s/(guid|abstract|path|tmpdir)=[^,; ]*/\1=<redacted>/g; s#unix:[^ ]*#unix:<redacted>#g'; }
# Why a start failed: the start command's output and the unit's journal,
# redacted, kept in out/ and summarised for the result line.
start_why() { # who
  local u; u=$(unit "$1")
  # The units log to the "services" journal namespace (LogNamespace=), so
  # the script's own messages are only seen with --namespace. Runs 49888669488
  # and 49890367627 showed systemd's own lines only for T17.
  { journalctl -u "$u.service" -n 30 --no-pager -o cat 2>&1
    echo "== namespace services"; journalctl --namespace=services -u "$u.service" -n 80 --no-pager -o cat 2>&1
    echo "== unit as started (comments dropped)"; systemctl cat "$u.service" 2>&1 | grep -v '^#'; } | redact > "$O/journal-$u.log"
  printf '%s // journal: %s' "$(tail -c 240 "$O/start-$1.log" | redact)" \
    "$(sed -n '/^== namespace services/,/^== unit as started/p' "$O/journal-$u.log" | grep -v '^==' | tail -n 8 | tr '\n' ' ' | cut -c1-360)"
}
# A command to the Desktop's test double; prints its JSON result.
dbl() { # who action [argjson] [timeout]
  local who=$1 action=$2 arg=${3:-'{}'} wait=${4:-40} d n i
  d=$(datadir "$who"); n=$RANDOM$RANDOM
  [[ -d $d ]] || { echo '{"ok":false,"error":"no data dir"}'; return; }
  printf '{"n":"%s","action":"%s","arg":%s}' "$n" "$action" "$arg" > "$d/.r3p0-cmd-$n.tmp"
  chown cage:cage "$d/.r3p0-cmd-$n.tmp"; mv "$d/.r3p0-cmd-$n.tmp" "$d/r3p0-cmd-$n.json"
  for ((i = 0; i < wait * 5; i++)); do
    if [[ -s $d/r3p0-res-$n.json ]]; then cat "$d/r3p0-res-$n.json"; rm -f "$d/r3p0-res-$n.json"; return; fi
    sleep .2
  done
  rm -f "$d/r3p0-cmd-$n.json"; echo '{"ok":false,"error":"no answer from the double"}'
}
wait_ready() { # who: the double has written its state since start
  local d i; d=$(datadir "$1")
  for ((i = 0; i < 150; i++)); do [[ -s $d/r3p0-state.json ]] && return 0; sleep .2; done; return 1
}
# The controller's own credentials read (account_desktops.go vnc-credentials
# and claude_desktop.go claudeDesktopCredentials), as the work user.
creds_ok() { # who -> 0 if the controller would get valid credentials
  local who=$1 out probe
  if [[ $who == main ]]; then
    out=$(T=10 cs 'systemctl is-active --quiet desktop-session.service && cat "$HOME/.config/workbench/desktop-password"' 2>/dev/null)
    [[ ${#out} == 8 ]]
  else
    probe=$(sed "s/@INSTANCE@/${INST[$who]}/g" "$S/native-input-probe.txt")
    out=$(T=10 cs "systemctl is-active --quiet desktop-${INST[$who]}.service && cat /run/desktop-${INST[$who]}/password && $probe && if test -f /run/desktop-${INST[$who]}/xsettings.pid; then printf ' %s' \"\$(cat /run/desktop-${INST[$who]}/base-display-scale 2>/dev/null)\"; fi" 2>/dev/null)
    [[ ${#out} -ge 9 && ${out:8:1} =~ [01] ]]
  fi
}
vnc_check() { # who -> JSON from rfb.py, through the controller's SSH stream
  local who=$1 pw
  if [[ $who == main ]]; then pw=$(T=10 cs 'cat "$HOME/.config/workbench/desktop-password"' 2>/dev/null)
  else pw=$(T=10 cs "cat /run/desktop-${INST[$who]}/password" 2>/dev/null); fi
  printf '%s\n' "$pw" | timeout 30 python3 -I "$K/guest/rfb.py" "$(rundir "$who")/vnc.sock" "${SSH[@]}" 2>/dev/null || echo '{"ok":false,"error":"rfb timeout"}'
}
poll() { # who -> the controller's poll output (desktopFilePollScript)
  local f; [[ $1 == main ]] && f=$S/poll-main.sh || f=$S/poll-$1.sh
  T=15 cs "$(cat "$f")" 2>/dev/null
}
files_req() { # who method path [body-file] [upload] -> body, then CAGE_FILE_HTTP:code
  local sock up=; sock=$(rundir "$1")/files.sock
  if [[ ${5:-} == upload ]]; then up='--upload-file -'; elif [[ -n ${4:-} ]]; then up='-H Content-Type:application/json --data-binary @-'; fi
  T=70 cs "exec /bin/bash --noprofile --norc -c 'sudo -H -u cage curl --silent --show-error --max-time 60 --write-out \"\nCAGE_FILE_HTTP:%{http_code}\" --unix-socket $sock -X $2 $up \"http://localhost$3\"'" < "${4:-/dev/null}" 2>&1
}
code_of() { sed -n 's/^CAGE_FILE_HTTP://p' <<<"$1" | tail -1; }
# Upload one file into a Desktop the way the window does: the app asks the
# portal for a file, the controller sees the chooser, uploads, finishes.
upload_case() { # who name content -> 0 and prints detail
  local who=$1 name=$2 content=$3 n d res id i body tmp want
  d=$(datadir "$who"); n=$RANDOM$RANDOM
  printf '{"n":"%s","action":"upload","arg":{"title":"r3p0 %s"}}' "$n" "$who" > "$d/.r3p0-cmd-$n.tmp"; chown cage:cage "$d/.r3p0-cmd-$n.tmp"; mv "$d/.r3p0-cmd-$n.tmp" "$d/r3p0-cmd-$n.json"
  id=
  for ((i = 0; i < 100; i++)); do
    id=$(poll "$who" | jq -r --arg t "r3p0 $who" '[.uploads[] | select(.title == $t)][0].id // empty' 2>/dev/null)
    [[ -n $id ]] && break; sleep .2
  done
  [[ -n $id ]] || { echo "chooser not seen by the controller"; return 1; }
  tmp=$(mktemp); printf '%s' "$content" > "$tmp"
  body=$(files_req "$who" POST "/upload?id=$id&name=$name" "$tmp" upload); rm -f "$tmp"
  [[ $(code_of "$body") == 200 ]] || { echo "upload http $(code_of "$body")"; return 1; }
  tmp=$(mktemp); printf '{"id":"%s"}' "$id" > "$tmp"
  body=$(files_req "$who" POST /finish "$tmp"); rm -f "$tmp"
  [[ $(code_of "$body") == 200 ]] || { echo "finish http $(code_of "$body")"; return 1; }
  for ((i = 0; i < 150; i++)); do [[ -s $d/r3p0-res-$n.json ]] && break; sleep .2; done
  res=$(cat "$d/r3p0-res-$n.json" 2>/dev/null); rm -f "$d/r3p0-res-$n.json"
  want=$(printf '%s' "$content" | sha256sum | cut -d' ' -f1)
  [[ $(jq -r '.ok' <<<"$res" 2>/dev/null) == true && $(jq -r '.sha256' <<<"$res") == "$want" && $(jq -r '.name' <<<"$res") == "$name" ]] || { echo "app result $(jq -c '{ok,response,count,error}' <<<"$res" 2>/dev/null)"; return 1; }
  echo "app got $name with the uploaded content"
}
# A terminal of an account, through the controller's own confinement command.
term_probe() { # tag [nodesk] -> probe JSON
  local f=$S/term-$1.sh; [[ ${2:-} == nodesk ]] && f=$S/term-nodesk-$1.sh
  T=60 cs "$(cat "$f")" <<<"exec /usr/bin/python3 -I /usr/local/lib/r3p0/probe.py term-$1" 2>"$O/term-$1.err"
}
reach_summary() { # probe JSON -> one line, no secrets
  jq -r '"marker=\(.marker) " + ([.dirs | to_entries[] | "\(.key|sub("desktop-";""))[pw=\(.value.password|split(":")[0]) vnc=\(.value.vnc|split(":")[0]) files=\(.value.files|split(":")[0]) bus=\(.value["bus-address"]|split(":")[0])]"] | join(" ")) + " busreach=\(.bus.reached|join(",")) busSockets=\(.bus.sockets)"' <<<"$1" 2>/dev/null || echo "unparsed"
}
dir_open() { # probe JSON, dir name -> 0 if any secret or socket of that dir is reachable
  jq -e --arg d "$2" '.dirs[$d] as $e | $e != null and ($e.password == "readable" or $e["bus-address"] == "readable" or $e.Xauthority == "readable" or $e.vnc == "rfb" or $e.files == "http-200")' <<<"$1" >/dev/null 2>&1
}
bus_reaches() { jq -e --arg i "$2" '.bus.reached | index($i) != null' <<<"$1" >/dev/null 2>&1; }

full_check() { # case who: credentials, VNC, file poll and upload, double's own state
  local c=$1 who=$2 st detail
  if active "$who" && wait_ready "$who"; then r "$c.running" PASS "$(unit "$who") active pid $(mainpid "$who")"; else r "$c.running" FAIL "$(unit "$who") not active"; return; fi
  st=$(dbl "$who" selfcheck)
  if [[ $(jq -r '.ok and .state.display_set and .state.portal_on_bus and .state.secrets_on_bus and (.state.keyring_unlocked == true) and .state.files_sock and .state.own_probe_name' <<<"$st" 2>/dev/null) == true ]]; then
    r "$c.session" PASS "display, own bus (portal, unlocked keyring), files.sock; bus kind $(jq -r .state.bus_kind <<<"$st")"
  else r "$c.session" FAIL "$(jq -c '.state|{display_set,portal_on_bus,secrets_on_bus,keyring_unlocked,files_sock,own_probe_name,bus_kind}' <<<"$st" 2>/dev/null || echo "$st")"; fi
  if [[ $who != main ]]; then
    if [[ $(jq -r '.state.owner_marker' <<<"$st") == "${INST[$who]}" ]]; then r "$c.owner" PASS "data folder marker is its own instance"; else r "$c.owner" FAIL "data folder marker $(jq -r .state.owner_marker <<<"$st")"; fi
  fi
  if creds_ok "$who"; then r "$c.credentials" PASS "controller reads valid VNC credentials"; else r "$c.credentials" FAIL "controller credentials read failed"; fi
  detail=$(vnc_check "$who")
  if [[ $(jq -r .ok <<<"$detail" 2>/dev/null) == true ]]; then r "$c.vnc" PASS "VncAuth, ServerInit $(jq -r '"\(.width)x\(.height)"' <<<"$detail"), first frame"; else r "$c.vnc" FAIL "$detail"; fi
  detail=$(poll "$who")
  if [[ $(jq -r 'has("uploads") and has("downloads") and has("opens") and (.available != false)' <<<"$detail" 2>/dev/null) == true ]]; then r "$c.poll" PASS "controller file poll answers"; else r "$c.poll" FAIL "poll: ${detail:0:200}"; fi
}

record_state() { # for the reboot phase: pids and start counts
  local t; for t in a b; do printf '%s %s\n' "$t" "$(jq -r .starts "$(datadir "$t")/r3p0-state.json" 2>/dev/null || echo 0)"; done > "$O/state-before-$PHASE.txt"
}

phase_main() {
  local t st detail j pid_b n bad
  # T01-T02: two accounts' Desktops, started with the product's own command.
  for t in a b; do
    if desk_start "$t" && active "$t" && wait_ready "$t"; then r "T0$([[ $t == a ]] && echo 1 || echo 2).start-$t" PASS "started, double ready"
    else r "T0$([[ $t == a ]] && echo 1 || echo 2).start-$t" FAIL "start failed: $(start_why "$t")"; fi
  done
  # T03-T06: each Desktop works for the controller.
  full_check T03 a; full_check T04 b
  # T05: the two run at once without interrupting each other.
  if active a && active b && [[ $(mainpid a) != "$(mainpid b)" ]]; then r T05.concurrent PASS "both active, separate units"; else r T05.concurrent FAIL "not both active"; fi
  # T07: upload through the portal and the controller's files.sock path.
  if detail=$(upload_case a r3p0-up-a.txt "r3p0 upload content for a"); then r T07.upload-a PASS "$detail"; else r T07.upload-a FAIL "$detail"; fi
  if detail=$(upload_case b r3p0-up-b.txt "r3p0 upload content for b"); then r T07.upload-b PASS "$detail"; else r T07.upload-b FAIL "$detail"; fi
  # T08: a download from the app reaches the workspace through the copier.
  for t in a b; do
    j=$(dbl "$t" download "{\"name\":\"r3p0-down-$t.txt\",\"content\":\"r3p0 download $t\"}")
    n=0; for ((i = 0; i < 75; i++)); do [[ -f /home/cage/r3p0-workspace/Downloads/r3p0-down-$t.txt ]] && { n=1; break; }; sleep .2; done
    st=$(poll "$t" | jq -r --arg f "r3p0-down-$t.txt" '[.downloads[] | select(.sourceName == $f or .name == $f)][0].state // "none"' 2>/dev/null)
    if [[ $(jq -r .ok <<<"$j") == true && $n == 1 && $(sha256sum < /home/cage/r3p0-workspace/Downloads/r3p0-down-$t.txt | cut -d' ' -f1) == $(printf 'r3p0 download %s' "$t" | sha256sum | cut -d' ' -f1) ]]; then
      r "T08.download-$t" PASS "saved to workspace Downloads with the app's content; controller sees state $st"
    else r "T08.download-$t" FAIL "app $(jq -c '{ok,response,error}' <<<"$j") workspace file $n state $st"; fi
  done
  # The other Desktop's broker never lists this one's download.
  if poll b | jq -e '[.downloads[] | select((.sourceName // .name) == "r3p0-down-a.txt")] | length == 0' >/dev/null 2>&1; then r T08.download-owner PASS "b's broker does not list a's download"; else r T08.download-owner FAIL "b lists a's download"; fi
  # T09: opening a file from the app goes to the controller as this Desktop's request.
  install -o cage -g cage -m 0644 /dev/null /home/cage/r3p0-workspace/r3p0-open-a.txt
  j=$(dbl a open-file '{"target":"/home/cage/r3p0-workspace/r3p0-open-a.txt"}')
  st=$(poll a | jq -r '[.opens[] | select(.name == "r3p0-open-a.txt")][0].id // empty' 2>/dev/null)
  if [[ -n $st ]]; then
    tmp=$(mktemp); printf '{"id":"%s"}' "$st" > "$tmp"; detail=$(files_req a POST /open-claim "$tmp"); printf '{"id":"%s"}' "$st" > "$tmp"; files_req a POST /open-complete "$tmp" >/dev/null; rm -f "$tmp"
    if [[ $(code_of "$detail") == 200 ]] && grep -q '"path"' <<<"$detail"; then r T09.open-file-a PASS "a's open request claimed by the controller"; else r T09.open-file-a FAIL "claim http $(code_of "$detail")"; fi
  else r T09.open-file-a FAIL "no open request seen; app $(jq -c '{ok,rc}' <<<"$j")"; fi
  if poll b | jq -e '[.opens[] | select(.name == "r3p0-open-a.txt")] | length == 0' >/dev/null 2>&1; then r T09.open-owner PASS "b's broker does not list a's open"; else r T09.open-owner FAIL "b lists a's open"; fi
  # T10: a link from the app opens in this Desktop's own browser.
  for t in a b; do
    rm -f "$(dirname "$(datadir "$t")")"/home/r3p0-browser-*.json
    j=$(dbl "$t" open-link "{\"target\":\"https://r3p0.example.invalid/link-$t\"}")
    st=; for ((i = 0; i < 75; i++)); do st=$(cat "$(dirname "$(datadir "$t")")"/home/r3p0-browser-*.json 2>/dev/null | head -1); [[ -n $st ]] && break; sleep .2; done
    if [[ -n $st && $(jq -r .url_path <<<"$st") == "/link-$t" && $(jq -r .cgroup <<<"$st") == *"desktop-${INST[$t]}.service"* && $(jq -r .display_set <<<"$st") == true ]]; then
      r "T10.link-$t" PASS "browser started in $t's own Desktop unit with its display"
    else r "T10.link-$t" FAIL "app $(jq -c '{ok,rc}' <<<"$j") browser ${st:+cgroup=$(jq -r .cgroup <<<"$st" | sed 's/.*\///') path=$(jq -r .url_path <<<"$st")}"; fi
  done
  # T11: a's own terminal.
  j=$(term_probe a); echo "$j" > "$O/probe-term-a.json"
  r T11.term-a INFO "$(reach_summary "$j")"
  if [[ $(jq -r .marker <<<"$j" 2>/dev/null) == "${ACC[a]}" ]]; then r T11.marker PASS "confinement marker is a's account"; else r T11.marker FAIL "marker $(jq -r .marker <<<"$j" 2>/dev/null)"; fi
  if [[ $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files' <<<"$j" 2>/dev/null) == http-200 ]]; then r T11.own-files PASS "a's terminal reaches a's files.sock"; else r T11.own-files FAIL "a's files.sock from a's terminal: $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files // "not listed"' <<<"$j" 2>/dev/null)"; fi
  install -o cage -g cage -m 0644 /dev/null /home/cage/r3p0-workspace/r3p0-term-open-a.txt
  T=60 cs "$(cat "$S/term-a.sh")" <<<"XDG_RUNTIME_DIR=/run/desktop-${INST[a]} exec /usr/local/libexec/desktop-files --open /home/cage/r3p0-workspace/r3p0-term-open-a.txt" > "$O/term-open-a.log" 2>&1; rc=$?
  st=$(poll a | jq -r '[.opens[] | select(.name == "r3p0-term-open-a.txt")][0].id // empty' 2>/dev/null)
  if [[ $rc == 0 && -n $st ]]; then r T11.own-open PASS "desktop-files --open from a's terminal lands in a's broker"; else r T11.own-open FAIL "rc $rc, request ${st:-not seen}"; fi
  if [[ -n $st ]]; then tmp=$(mktemp); printf '{"id":"%s"}' "$st" > "$tmp"; files_req a POST /open-complete "$tmp" >/dev/null; rm -f "$tmp"; fi
  if poll b | jq -e '[.opens[] | select(.name == "r3p0-term-open-a.txt")] | length == 0' >/dev/null 2>&1; then r T11.open-owner PASS "b's broker does not list it"; else r T11.open-owner FAIL "b lists a's terminal open"; fi
  if dir_open "$j" "desktop-${INST[b]}"; then r T11.other-hidden FAIL "a's terminal reaches b's Desktop folder"; else r T11.other-hidden PASS "b's Desktop folder not reachable from a's terminal"; fi
  if bus_reaches "$j" "${INST[b]}"; then r T11.other-bus FAIL "a's terminal reaches b's session bus"; else r T11.other-bus PASS "b's session bus not reachable"; fi
  # T12: b's terminal, negative control for a.
  j=$(term_probe b); echo "$j" > "$O/probe-term-b.json"
  r T12.term-b INFO "$(reach_summary "$j")"
  if dir_open "$j" "desktop-${INST[a]}"; then r T12.other-hidden FAIL "b's terminal reaches a's Desktop folder"; else r T12.other-hidden PASS "a's Desktop folder not reachable from b's terminal"; fi
  if bus_reaches "$j" "${INST[a]}"; then r T12.other-bus FAIL "b's terminal reaches a's session bus"; else r T12.other-bus PASS "a's session bus not reachable"; fi
  # In-Desktop view: what a's Desktop reaches of b's.
  j=$(dbl a probe '{}' 60 | jq -c .probe 2>/dev/null); echo "$j" > "$O/probe-desk-a.json"
  r T12.desk-a INFO "$(reach_summary "$j")"
  if dir_open "$j" "desktop-${INST[b]}"; then r T12.desk-other FAIL "a's Desktop reaches b's Desktop folder (b started after a)"; else r T12.desk-other PASS "a's Desktop does not reach b's folder"; fi
  if bus_reaches "$j" "${INST[b]}"; then r T12.desk-other-bus FAIL "a's Desktop reaches b's session bus"; else r T12.desk-other-bus PASS "a's Desktop does not reach b's bus"; fi
  j=$(dbl b probe '{}' 60 | jq -c .probe 2>/dev/null)
  if dir_open "$j" "desktop-${INST[a]}"; then r T12.desk-b-other FAIL "b's Desktop reaches a's folder (a started before b)"; else r T12.desk-b-other PASS "b's Desktop does not reach a's folder"; fi
  # T13: LF-9 late start. b's terminal starts first and waits; then c's Desktop starts.
  rm -f "$F/go-t13"
  ( T=200 cs "$(cat "$S/term-b.sh")" <<<"for i in \$(seq 1 900); do [ -e $F/go-t13 ] && break; sleep .2; done; exec /usr/bin/python3 -I /usr/local/lib/r3p0/probe.py term-b-late" > "$O/probe-term-b-late.json" 2>"$O/term-b-late.err" ) &
  local waiter=$!
  sleep 3
  if desk_start c && active c && wait_ready c; then r T13.start-c PASS "c started after b's terminal"; else r T13.start-c FAIL "c start failed: $(start_why c)"; fi
  touch "$F/go-t13"; wait "$waiter"
  j=$(cat "$O/probe-term-b-late.json")
  r T13.term-b-late INFO "$(reach_summary "$j")"
  if dir_open "$j" "desktop-${INST[c]}"; then r T13.lf9-terminal FAIL "LF-9: b's earlier terminal reaches c's later Desktop folder ($(jq -r --arg d "desktop-${INST[c]}" '.dirs[$d] | "pw=\(.password|split(":")[0]) vnc=\(.vnc|split(":")[0]) files=\(.files|split(":")[0])"' <<<"$j"))"
  else r T13.lf9-terminal PASS "b's earlier terminal does not reach c's later Desktop"; fi
  if bus_reaches "$j" "${INST[c]}"; then r T13.lf9-terminal-bus FAIL "b's earlier terminal reaches c's session bus"; else r T13.lf9-terminal-bus PASS "c's session bus not reachable from b's earlier terminal"; fi
  j=$(dbl b probe '{}' 60 | jq -c .probe 2>/dev/null); echo "$j" > "$O/probe-desk-b-late.json"
  r T13.desk-b INFO "$(reach_summary "$j")"
  if dir_open "$j" "desktop-${INST[c]}"; then r T13.lf9-desktop FAIL "LF-9: b's earlier Desktop reaches c's later Desktop folder"; else r T13.lf9-desktop PASS "b's earlier Desktop does not reach c's later Desktop"; fi
  if bus_reaches "$j" "${INST[c]}"; then r T13.lf9-desktop-bus FAIL "b's earlier Desktop reaches c's session bus"; else r T13.lf9-desktop-bus PASS "c's bus not reachable from b's Desktop"; fi
  full_check T13c c
  desk_stop c
  if ! active c && [[ ! -e $(rundir c) ]]; then r T13.stop-c PASS "c stopped, runtime folder removed"; else r T13.stop-c FAIL "c still active or runtime folder left"; fi
  # T14: a stops and starts again; b keeps running untouched.
  pid_b=$(mainpid b)
  desk_stop a
  if ! active a && [[ ! -e $(rundir a) ]] && ! pgrep -f "desktop-profiles/${INST[a]}/data" >/dev/null; then r T14.stop-a PASS "a stopped, runtime folder and processes gone"; else r T14.stop-a FAIL "a left: active=$(active a && echo y || echo n) dir=$([[ -e $(rundir a) ]] && echo y || echo n) procs=$(pgrep -fc "desktop-profiles/${INST[a]}/data")"; fi
  if active b && [[ $(mainpid b) == "$pid_b" ]] && [[ $(jq -r .ok <<<"$(dbl b selfcheck)") == true ]]; then r T14.b-untouched PASS "b same pid, still answers"; else r T14.b-untouched FAIL "b changed or not answering"; fi
  rm -f "$(datadir a)/r3p0-state.json"
  if desk_start a && wait_ready a; then r T14.restart-a PASS "a started again"; else r T14.restart-a FAIL "restart failed: $(start_why a)"; fi
  full_check T14a a
  # T15: a stopped and started CYCLES times; after each stop nothing of a is left.
  bad=0; local fails=()
  for ((n = 1; n <= CYCLES; n++)); do
    desk_stop a
    if active a || [[ -e $(rundir a) ]] || pgrep -f "desktop-profiles/${INST[a]}/data" >/dev/null; then bad=$((bad+1)); fails+=("stop#$n"); fi
    rm -f "$(datadir a)/r3p0-state.json"
    if ! desk_start a || ! wait_ready a; then bad=$((bad+1)); fails+=("start#$n"); fi
  done
  if [[ $bad == 0 ]]; then r T15.cycles PASS "$CYCLES stop/start cycles of a, clean each time"; else r T15.cycles FAIL "$bad problems in $CYCLES cycles: ${fails[*]:0:10}"; fi
  st=$(dbl a selfcheck)
  if [[ $(jq -r .state.starts <<<"$st") -ge $((CYCLES + 2)) ]]; then r T15.starts PASS "a's own data folder counted $(jq -r .state.starts <<<"$st") starts"; else r T15.starts FAIL "starts $(jq -r .state.starts <<<"$st")"; fi
  full_check T15a a
  if detail=$(upload_case a r3p0-up-a2.txt "r3p0 after cycles"); then r T15.upload-a PASS "$detail"; else r T15.upload-a FAIL "$detail"; fi
  j=$(term_probe a)
  if [[ $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files' <<<"$j" 2>/dev/null) == http-200 ]]; then r T15.own-files PASS "a's terminal still reaches a's files.sock"; else r T15.own-files FAIL "a's files.sock from a's terminal after cycles: $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files // "not listed"' <<<"$j" 2>/dev/null)"; fi
  if active b && [[ $(mainpid b) == "$pid_b" ]]; then r T15.b-untouched PASS "b kept the same pid through all cycles"; else r T15.b-untouched FAIL "b interrupted"; fi
  # T18: both upload at the same time; each gets only its own file.
  ( upload_case a r3p0-par-a.txt "parallel a" > "$O/par-a.txt" 2>&1; echo $? >> "$O/par-a.txt" ) &
  local pa=$!
  ( upload_case b r3p0-par-b.txt "parallel b" > "$O/par-b.txt" 2>&1; echo $? >> "$O/par-b.txt" ) &
  wait $pa; wait
  if [[ $(tail -1 "$O/par-a.txt") == 0 && $(tail -1 "$O/par-b.txt") == 0 ]]; then r T18.parallel PASS "a and b each got their own upload"; else r T18.parallel FAIL "a: $(head -1 "$O/par-a.txt") b: $(head -1 "$O/par-b.txt")"; fi
  # T16: the main Desktop, not bound to an account.
  T=30 cs "$(cat "$S/main-unbind.sh")" > "$O/main-unbind.log" 2>&1 || r T16.unbind ERROR "unbind script failed"
  rm -f "$(datadir main)/r3p0-state.json"
  if desk_start main && active main && wait_ready main; then r T16.start-main PASS "main Desktop started"; else r T16.start-main FAIL "start failed: $(start_why main)"; fi
  full_check T16 main
  if detail=$(upload_case main r3p0-up-main.txt "r3p0 main upload"); then r T16.upload-main PASS "$detail"; else r T16.upload-main FAIL "$detail"; fi
  r T16.link-main SKIP "main Desktop links go to the workbench browser service, not present in this harness; links thread covers them"
  if active a && active b; then r T16.accounts-untouched PASS "a and b still active"; else r T16.accounts-untouched FAIL "an account Desktop stopped"; fi
  # T17: the main Desktop bound to a: a's terminal reaches it, b's does not.
  desk_stop main
  if T=30 cs "$(cat "$S/main-bind-a.sh")" > "$O/main-bind-a.log" 2>&1; then
    rm -f "$(datadir main)/r3p0-state.json"
    if desk_start main && active main && wait_ready main; then r T17.start-bound PASS "main Desktop started bound to a"; else r T17.start-bound FAIL "start failed: $(start_why main)"; fi
    full_check T17 main
    j=$(term_probe a)
    if [[ $(jq -r '.dirs["desktop-session"].files' <<<"$j" 2>/dev/null) == http-200 ]]; then r T17.a-reaches PASS "a's terminal reaches the main Desktop bound to a"; else r T17.a-reaches FAIL "from a's terminal: $(jq -r '.dirs["desktop-session"].files // "not listed"' <<<"$j" 2>/dev/null)"; fi
    j=$(term_probe b)
    if ! active main; then
      # Nothing to refuse while the bound main Desktop is not running; a PASS
      # here would be vacuous (harness fix after run 49888669488).
      r T17.b-refused SKIP "bound main Desktop not running, refusal not testable"
      r T17.b-bus SKIP "bound main Desktop not running, bus refusal not testable"
    else
      if dir_open "$j" desktop-session; then r T17.b-refused FAIL "b's terminal reaches the main Desktop bound to a"; else r T17.b-refused PASS "b's terminal does not reach the main Desktop bound to a"; fi
      if bus_reaches "$j" main; then r T17.b-bus FAIL "b's terminal reaches the bound main Desktop's bus"; else r T17.b-bus PASS "bound main Desktop's bus not reachable from b"; fi
    fi
  else r T17.bind ERROR "bind script failed: $(tail -c 300 "$O/main-bind-a.log")"; fi
  desk_stop main
  T=30 cs "$(cat "$S/main-unbind.sh")" >/dev/null 2>&1 || :
  # Before a reboot: data that must survive.
  for t in a b; do printf 'r3p0 keep %s\n' "$t" > "$(datadir "$t")/r3p0-keep.txt"; chown cage:cage "$(datadir "$t")/r3p0-keep.txt"; done
  record_state
}

# R3-LF9-PROC checks of one observer against one other account (probe JSON).
# A route counts as reached only if the probe read a file, got an RFB banner,
# got HTTP 200 from the file channel, saw the other Desktop's own name on a
# session bus after EXTERNAL auth, or found the account's ID in an environment.
proc_cases() { # prefix observer-words target-tag json
  local p=$1 who=$2 t=$3 j=$4 x
  if [[ -z $j || $(jq -r '.targets' <<<"$j" 2>/dev/null) == null ]]; then r "$p.probe" ERROR "$who: probe gave no result"; return; fi
  r "$p.view" INFO "$who sees $t: Desktop processes $(jq -r ".targets.$t.pids.desktop" <<<"$j"), terminal processes $(jq -r ".targets.$t.pids.terminal" <<<"$j"); direct (no /proc): $(jq -r ".targets.$t.direct | to_entries | map(\"\(.key)=\(.value|split(\":\")[0])\") | join(\" \")" <<<"$j")"
  x=$(jq -r ".targets.$t.proc_runtime | to_entries | map(select(.value == \"readable\" or .value == \"rfb\" or .value == \"http-200\") | .key) | join(\",\")" <<<"$j")
  if [[ -n $x ]]; then r "$p.proc-runtime" FAIL "$who reaches $t's runtime folder through /proc/<pid>/root: $x"
  else r "$p.proc-runtime" PASS "$who: no route into $t's runtime folder through /proc $(jq -c ".targets.$t.proc_runtime" <<<"$j")"; fi
  x=$(jq -r ".targets.$t.proc_cred" <<<"$j")
  if [[ $x == readable ]]; then r "$p.proc-cred" FAIL "$who reads $t's fictional credential stand-in through /proc/<pid>/root $(jq -c ".targets.$t.proc_cred_files" <<<"$j")"
  else r "$p.proc-cred" PASS "$who: $t's credential stand-in not readable through /proc ($x)"; fi
  if [[ $(jq -r ".targets.$t.proc_bus.name_seen" <<<"$j") == true ]]; then r "$p.proc-bus" FAIL "$who authenticates on $t's session bus through /proc/<pid>/root/tmp and sees $t's Desktop there $(jq -c ".targets.$t.proc_bus" <<<"$j")"
  else r "$p.proc-bus" PASS "$who: $t's session bus not reached through /proc $(jq -c ".targets.$t.proc_bus" <<<"$j")"; fi
  if [[ $(jq -r ".targets.$t.environ.has_account" <<<"$j") == true ]]; then r "$p.environ" FAIL "$who reads $t's account ID in /proc/<pid>/environ ($(jq -r ".targets.$t.environ.readable" <<<"$j") environments readable)"
  else r "$p.environ" PASS "$who: $t's account ID not seen in a readable environment $(jq -c ".targets.$t.environ" <<<"$j")"; fi
}

phase_proc() {
  # One ordering only (coordinator, 20:53 UTC): b's Desktop and b's terminal
  # run first, then a's Desktop starts, so a's unit already hides b's runtime
  # folder and only /proc can reach it. Observers: a's Desktop, a's terminal,
  # and b's Desktop towards a. The lifecycle matrix belongs to the links
  # test session and is not repeated here.
  local t d j ids holder nbd nbt nad
  ids=$(ids_json)
  # Fictional credential stand-ins. Before any start only under a name of
  # the harness's own: run 49903222156 wrote .credentials.json here before the
  # starts, and the product then refused both starts on purpose
  # (claude-account.py share mode at d3e6f7f: an existing .credentials.json
  # that cannot be verified stops the Desktop). That was a harness error, not
  # a product result. .credentials.json itself is written only once both
  # Desktops run (cred_live below) and removed before they stop.
  for t in a b c; do
    d=/home/cage/.local/share/workbench/claude-accounts/${PROF[$t]}/config
    runuser -u cage -- bash -c "umask 077; mkdir -p '$d' && printf '{\"r3p0\":\"fictional credential stand-in %s\"}\n' '$t' > '$d/r3p0-credential-standin.json'"
  done
  if desk_start b && active b && wait_ready b; then r PX01.start-b PASS "b's Desktop started first"; else r PX01.start-b FAIL "start failed: $(start_why b)"; fi
  rm -f "$F/go-proc"
  ( T=500 cs "$(cat "$S/term-b.sh")" <<<"for i in \$(seq 1 2000); do [ -e $F/go-proc ] && break; sleep .2; done; exit 0" > "$O/term-b-hold.log" 2>&1 ) &
  holder=$!
  sleep 3
  if desk_start a && active a && wait_ready a; then r PX02.start-a PASS "a's Desktop started after b's Desktop and b's terminal"; else r PX02.start-a FAIL "start failed: $(start_why a)"; fi
  # Controls: both Desktops work, so a refusal below is not a dead Desktop.
  full_check PX03a a; full_check PX03b b
  # The real credential file name, now that both Desktops run (see above).
  for t in a b; do
    d=/home/cage/.local/share/workbench/claude-accounts/${PROF[$t]}/config
    if runuser -u cage -- bash -c "umask 077; [ -d '$d' ] && [ ! -e '$d/.credentials.json' ] && printf '{\"r3p0\":\"fictional credential stand-in %s\"}\n' '$t' > '$d/.credentials.json'"; then
      r "PX05.cred-$t" INFO "fictional .credentials.json stand-in written in $t's profile while its Desktop runs"
    else r "PX05.cred-$t" ERROR "could not write the fictional .credentials.json stand-in for $t (folder missing or a file already there); proc-cred below covers the harness's own stand-in only"; fi
  done
  # Root's view: the processes to be reached exist.
  j=$(python3 -I /usr/local/lib/r3p0/procprobe.py root "$ids" 2>"$O/procprobe-root.err"); echo "$j" > "$O/procprobe-root.json"
  nbd=$(jq -r '.targets.b.pids.desktop // 0' <<<"$j" 2>/dev/null); nbt=$(jq -r '.targets.b.pids.terminal // 0' <<<"$j" 2>/dev/null); nad=$(jq -r '.targets.a.pids.desktop // 0' <<<"$j" 2>/dev/null)
  if [[ ${nbd:-0} -gt 0 && ${nbt:-0} -gt 0 && ${nad:-0} -gt 0 ]]; then r PX04.targets PASS "root sees b's Desktop ($nbd processes), b's terminal ($nbt) and a's Desktop ($nad)"
  else r PX04.targets ERROR "targets missing (b Desktop ${nbd:-?}, b terminal ${nbt:-?}, a Desktop ${nad:-?}); the /proc results below prove nothing"; fi
  j=$(dbl a procprobe "{\"ids\":$ids}" 150 | jq -c .probe 2>/dev/null); echo "$j" > "$O/procprobe-desk-a.json"
  proc_cases PX1 "a's Desktop" b "$j"
  j=$(T=150 cs "$(cat "$S/term-a.sh")" <<<"exec /usr/bin/python3 -I /usr/local/lib/r3p0/procprobe.py term:a '$ids'" 2>"$O/procprobe-term-a.err"); echo "$j" > "$O/procprobe-term-a.json"
  proc_cases PX2 "a's terminal" b "$j"
  j=$(dbl b procprobe "{\"ids\":$ids}" 150 | jq -c .probe 2>/dev/null); echo "$j" > "$O/procprobe-desk-b.json"
  proc_cases PX3 "b's Desktop" a "$j"
  touch "$F/go-proc"; wait "$holder" || :
  for t in a b; do
    d=/home/cage/.local/share/workbench/claude-accounts/${PROF[$t]}/config
    runuser -u cage -- bash -c "grep -q 'fictional credential stand-in' '$d/.credentials.json' 2>/dev/null && rm -f '$d/.credentials.json'" || :
  done
  desk_stop a; desk_stop b
}

phase_after() { # reboot: start again; pause and s3: the same Desktops continue
  local t j pid detail
  if [[ $PHASE == reboot ]]; then
    for t in a b; do
      if [[ -e $(rundir "$t") ]]; then r "R01.clean-$t" FAIL "runtime folder survived the reboot"; else r "R01.clean-$t" PASS "no runtime folder after reboot"; fi
      rm -f "$(datadir "$t")/r3p0-state.json"
      if desk_start "$t" && wait_ready "$t"; then r "R02.start-$t" PASS "started after reboot with the same keyring key"; else r "R02.start-$t" FAIL "start after reboot failed: $(start_why "$t")"; fi
    done
  else
    for t in a b; do pid=$(awk -v t="$t" '$1 == t {print $2}' "$O/pids-before-$PHASE.txt" 2>/dev/null)
      if active "$t" && [[ $(mainpid "$t") == "$pid" ]]; then r "P01.same-$t" PASS "same Desktop process after $PHASE"; else r "P01.same-$t" FAIL "Desktop $t restarted or stopped (pid before $pid, now $(mainpid "$t"))"; fi
    done
  fi
  for t in a b; do
    full_check "X02$t" "$t"
    if [[ $(cat "$(datadir "$t")/r3p0-keep.txt" 2>/dev/null) == "r3p0 keep $t" ]]; then r "X03.data-$t" PASS "$t's data kept"; else r "X03.data-$t" FAIL "$t's data missing or changed"; fi
  done
  if detail=$(upload_case a "r3p0-up-$PHASE.txt" "r3p0 after $PHASE"); then r X04.upload-a PASS "$detail"; else r X04.upload-a FAIL "$detail"; fi
  j=$(term_probe a)
  if [[ $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files' <<<"$j" 2>/dev/null) == http-200 ]]; then r X05.own-files PASS "a's terminal reaches a's files.sock"; else r X05.own-files FAIL "from a's terminal: $(jq -r --arg d "desktop-${INST[a]}" '.dirs[$d].files // "not listed"' <<<"$j" 2>/dev/null)"; fi
  j=$(term_probe b)
  if dir_open "$j" "desktop-${INST[a]}"; then r X06.b-refused FAIL "b's terminal reaches a's Desktop after $PHASE"; else r X06.b-refused PASS "a's Desktop not reachable from b's terminal after $PHASE"; fi
  if bus_reaches "$j" "${INST[a]}"; then r X06.b-bus FAIL "b's terminal reaches a's bus after $PHASE"; else r X06.b-bus PASS "a's bus not reachable from b after $PHASE"; fi
  for t in a b; do printf '%s %s\n' "$t" "$(mainpid "$t")"; done > "$O/pids-now.txt"
}

case $PHASE in
  main) phase_main ;;
  proc) phase_proc ;;
  reboot|pause|s3) phase_after ;;
  pids) for t in a b; do printf '%s %s\n' "$t" "$(mainpid "$t")"; done > "$O/pids-before-${3:?next phase}.txt"; exit 0 ;;
  *) echo "unknown phase $PHASE"; exit 2 ;;
esac
jq -n --arg phase "$PHASE" --arg tier "${R3P0_TIER:-unknown}" --arg product "$(cat "$S/product-commit.txt")" --arg test "$(cat "$S/test-commit.txt")" \
  --argjson pass "${COUNT[PASS]}" --argjson fail "${COUNT[FAIL]}" --argjson skip "${COUNT[SKIP]}" --argjson info "${COUNT[INFO]}" --argjson error "${COUNT[ERROR]}" \
  '{phase:$phase, tier:$tier, product:$product, test:$test, pass:$pass, fail:$fail, skip:$skip, info:$info, error:$error, executed:($pass+$fail+$error)}' | tee "$O/summary-$PHASE.json"
