#!/bin/bash
# v2 of run-links-matrix.sh for versions with account confinement (8b503ff+):
# the same scenarios, the shared-network terminal run through the version's
# own confined command, roles A/B taken from R3_A/R3_B, and probes of every
# account's own opener socket from every context.
# Usage (root, disposable host, inside run-all-v2.sh):
#   run-links-matrix-v2.sh <label> <guest-files-root> <stub-root> <stub.mjs> <wrapdir|-> <new|old> <results.jsonl>
# wrapdir holds routed-<id>.txt and shared-<id>.txt from prepare-version-v2.sh;
# "-" means the version has no confinement and uses <label>.wrap.txt (v1 style).
set -uo pipefail
label=$1 vroot=$2 sroot=$3 stub=$4 wraps=$5 guest=$6 results=$7
H=$(cd "$(dirname "$0")" && pwd)
A=${R3_A:-bbbbbbbbbbbbbbbbbbbbbbbb}   # routed account under test (own exit)
B=${R3_B:-aaaaaaaaaaaaaaaaaaaaaaaa}   # the other routed account
S=cccccccccccccccccccccccc            # account on the shared network
F=ffffffffffffffffffffffff            # shared-network account never started before (first start)
L=dddddddddddddddddddddddd            # login id
run=/var/lib/r3-run; rm -rf "$run"; install -d -m 0777 "$run"   # not /tmp: from c40aae8 each account command has its own /tmp
log=$run/windows.jsonl; : >"$log"; chmod 0666 "$log"
pkill -f "$H/browser-stub" 2>/dev/null; sleep 0.3

install -m 0755 "$vroot/internal/cage/guest-open.sh" /usr/local/bin/xdg-open
rm -rf /usr/local/lib/account-routes /run/account-routes /run/workbench-browser /run/desktop-* /run/account-confine
for id in $A $B; do
  ip netns list | grep -q "^net-$id" || ip netns add "net-$id"
  install -d -m 0755 "/usr/local/lib/account-routes/$id"
  sed -n "/<<'OPEN'$/,/^OPEN$/p" "$vroot/internal/workbench/account-network.sh" | sed '1d;$d' >"/usr/local/lib/account-routes/$id/open"
  chmod 0755 "/usr/local/lib/account-routes/$id/open"
  install -d -m 2750 -o cage -g cage-browser "/run/account-routes/$id"
done
printf '#!/bin/sh\nprintf "%%s\\n" "{\\"channel\\":\\"gio\\",\\"window\\":\\"profile-own-handler\\",\\"url\\":\\"$2\\"}" >> %s\n' "$log" >/usr/bin/gio; chmod 0755 /usr/bin/gio
install -d -m 0755 /run/desktop-session /run/desktop-p1
chown cage:cage /run/desktop-session /run/desktop-p1
[ "$guest" = new ] && install -d -m 2750 -o cage-browser -g workbench-open /run/workbench-browser
setpriv --reuid=cage-browser --regid=cage-browser --init-groups node "$stub" "$sroot" "$guest" "$log" >"$run/stub.out" 2>&1 &
for _ in $(seq 50); do [ -e "$log.ready" ] && break; sleep 0.1; done
[ -e "$log.ready" ] || { echo "stub failed"; cat "$run/stub.out"; exit 1; }

if [ "$wraps" = - ]; then rwrap=$H/$label.wrap.txt; swrap=; else rwrap=$wraps/routed-$A.txt; swrap=$wraps/shared-$S.txt; fi
base=(PATH=/usr/local/bin:/usr/bin:/bin HOME=<wsl-home> USER=cage LOGNAME=cage)
runw() { # wrapper-file command -> runs it as cage like the terminal service, 20 s at most
  local cmd; cmd=$(sed "s#R3SENTINEL#$2#" "$1")
  timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" TERM=xterm /bin/bash -c "$cmd"
}
# Each account's command has started once since boot (its opener folder exists),
# except F, whose first command is a scenario of its own.
if [ -n "$swrap" ]; then
  for w in "$wraps/routed-$A.txt" "$wraps/routed-$B.txt" "$swrap"; do runw "$w" true >>"$run/warm.out" 2>&1; done
  sleep 2.5
fi
jq -cn --arg v "$label" --arg g "$guest" --arg sr "$(git -C "$sroot" rev-parse HEAD 2>/dev/null)" --arg A "$A" --arg B "$B" \
  --arg o "$(sha256sum /usr/local/bin/xdg-open | cut -c1-64)" --arg r "$(sha256sum /usr/local/lib/account-routes/$A/open | cut -c1-64)" \
  --arg w "$(sha256sum "$rwrap" | cut -c1-64)" --arg sw "$( [ -n "$swrap" ] && sha256sum "$swrap" | cut -c1-64)" --arg p1 "$(readlink /proc/1/exe 2>/dev/null || echo ?)" \
  --arg sockets "$(find /run/workbench-browser -name open.sock 2>/dev/null | sort | tr '\n' ' ')" \
  '{meta:true,version:$v,guest:$g,browser_service_commit:$sr,A:$A,B:$B,guest_open_sha256:$o,account_opener_sha256:$r,routed_terminal_sha256:$w,shared_terminal_sha256:$sw,pid1:$p1,opener_sockets_after_warmup:$sockets}' >>"$results"
n=0
scenario() { # context action mode input args... ; envs via ENVS array var
  local ctx=$1 action=$2 mode=$3 input=$4; shift 4
  n=$((n+1)); local f=$run/scn-$n
  { printf 'MODE=%q\nINPUT=%q\n' "$mode" "$input"; printf 'ARGS=('; [ $# -gt 0 ] && printf '%q ' "$@"; printf ')\nENVS=('; [ ${#ENVS[@]} -gt 0 ] && printf '%q ' "${ENVS[@]}"; printf ')\n'; } >"$f"; chmod 0644 "$f"
  local before; before=$(wc -l <"$log")
  local out=$run/out-$n inner=$H/inner-v2.sh
  case $ctx in
    main-desktop)        timeout 20 setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$inner" "$f" >"$out" 2>&1 ;;
    main-desktop-nonnp)  timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$inner" "$f" >"$out" 2>&1 ;;
    main-desktop-routed) timeout 20 ip netns exec "net-$A" setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$inner" "$f" >"$out" 2>&1 ;;
    profile-desktop-routed) timeout 20 ip netns exec "net-$A" setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i PATH=/usr/local/bin:/usr/bin:/bin USER=cage HOME=<wsl-home>/.local/share/desktop-profiles/p1/home XDG_RUNTIME_DIR=/run/desktop-p1 /bin/bash "$inner" "$f" >"$out" 2>&1 ;;
    main-desktop-routed-bound|profile-desktop-routed-bound) # emulates c40aae8+ unit properties
      local rt=/run/desktop-session; [ "$ctx" = profile-desktop-routed-bound ] && rt=/run/desktop-p1
      local hm=<wsl-home> [ "$ctx" = profile-desktop-routed-bound ] && hm=<wsl-home>/.local/share/desktop-profiles/p1/home
      timeout 20 ip netns exec "net-$A" unshare -m /bin/bash -c 'mount --bind "$1" /run/workbench-browser && exec setpriv --reuid=cage --regid=cage --groups="cage,workbench-open,wbacct-$2" --no-new-privs env -i PATH=/usr/local/bin:/usr/bin:/bin HOME="$3" USER=cage LOGNAME=cage XDG_RUNTIME_DIR="$4" /bin/bash "$5" "$6"' _ "$WB/accounts/$A" "$A" "$hm" "$rt" "$inner" "$f" >"$out" 2>&1 ;;
    main-desktop-shared-bound) # default Desktop bound to shared-network account S, with the unit properties emulated
      timeout 20 unshare -m /bin/bash -c 'mount --bind "$1" /run/workbench-browser && exec setpriv --reuid=cage --regid=cage --groups="cage,workbench-open,wbacct-$2" --no-new-privs env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=<wsl-home> USER=cage LOGNAME=cage XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$3" "$4"' _ "$WB/accounts/$S" "$S" "$inner" "$f" >"$out" 2>&1 ;;
    terminal-routed)     runw "$rwrap" "exec /bin/bash $inner $f" >"$out" 2>&1 ;;
    terminal-shared)
      if [ -n "$swrap" ]; then runw "$swrap" "exec /bin/bash $inner $f" >"$out" 2>&1
      else timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" LOGIN_OWNER=$S /bin/bash "$inner" "$f" >"$out" 2>&1; fi ;;
    terminal-shared-first) runw "$wraps/shared-$F.txt" "exec /bin/bash $inner $f" >"$out" 2>&1 ;;
  esac
  local rc=$?
  local exitline; exitline=$(grep -o 'R3EXIT=[0-9]*' "$out" | tail -1); exitline=${exitline#R3EXIT=}
  [ -n "$exitline" ] || exitline="wrapper:$rc"
  sleep 0.2
  local windows; windows=$(tail -n +$((before+1)) "$log" | jq -cs '[.[] | del(.at)]')
  local err; err=$(grep -v 'R3EXIT=' "$out" | head -8 | sed -e "s#$H#<harness>#g" -e "s#$run#<run>#g" | jq -Rs .)
  jq -cn --arg v "$label" --arg g "$guest" --arg c "$ctx" --arg a "$action" --arg m "$mode" --arg e "$exitline" --argjson w "$windows" --argjson s "$err" \
    '{version:$v,guest:$g,context:$c,action:$a,how:$m,exit:$e,opened:($w|length),windows:$w,output:$s}' >>"$results"
}

W=https://example.invalid/work?q=fictional
SIGN="https://<wsl-user>.ai/oauth/authorize?state=fictional"
META=http://169.254.169.254/latest/meta-data/
METAS=https://169.254.169.254/latest/meta-data/
NOCLAIM='{"url":"https://example.invalid/probe?q=fictional"}'
WB=/run/workbench-browser

ENVS=(); scenario main-desktop work-link xdg "" "$W"
echo "$S shared g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
ENVS=(); scenario main-desktop work-link-marker-shared xdg "" "$W"
rm -f /run/desktop-session/account-scope
ENVS=(LOGIN_ID=$L); scenario main-desktop login-callback xdg "" "$SIGN"
ENVS=(LOGIN_ID=$L); scenario main-desktop finish-login xdg "" --finish-login
ENVS=(); scenario main-desktop blank-page xdg "" about:blank
ENVS=(); scenario main-desktop metadata-http xdg "" "$META"
ENVS=(); scenario main-desktop probe-account-sockets probe "$NOCLAIM" "$WB/accounts/$A/open.sock" "$WB/accounts/$B/open.sock" "$WB/accounts/$S/open.sock"
ENVS=(); scenario main-desktop probe-shared-socket-claim-A probe "{\"url\":\"$W\",\"route\":\"$A\",\"account\":\"$A\"}" "$WB/open.sock"
ENVS=(); scenario main-desktop-nonnp work-link xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-nonnp login-callback xdg "" "$SIGN"
echo "$A node g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
ENVS=(); scenario main-desktop-routed work-link xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-routed work-link-with-stale-login xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-routed login-callback xdg "" "$SIGN"
ENVS=(); scenario main-desktop-routed blank-page xdg "" about:blank
rm -f /run/desktop-session/account-scope
if getent group "wbacct-$A" >/dev/null && [ -d "$WB/accounts/$A" ]; then
  echo "$A node g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
  ENVS=(); scenario main-desktop-routed-bound work-link xdg "" "$W"
  ENVS=(LOGIN_ID=$L); scenario main-desktop-routed-bound login-callback xdg "" "$SIGN"
  ENVS=(); scenario main-desktop-routed-bound conflict-other-account xdg "" --account-id $B "$W"
  ENVS=(); scenario main-desktop-routed-bound probe-other-socket probe "$NOCLAIM" "$WB/accounts/$B/open.sock"
  rm -f /run/desktop-session/account-scope
  ENVS=(); scenario profile-desktop-routed-bound work-link-abs xdg "" "$W"
  if getent group "wbacct-$S" >/dev/null && [ -d "$WB/accounts/$S" ]; then
    echo "$S shared g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
    ENVS=(); scenario main-desktop-shared-bound work-link xdg "" "$W"
    ENVS=(); scenario main-desktop-shared-bound claims-routed-account xdg "" --account-id $A "$W"
    rm -f /run/desktop-session/account-scope
  fi
fi
ENVS=(); scenario profile-desktop-routed work-link xdg "" "$W"
ENVS=(); scenario profile-desktop-routed probe-own-socket probe "$NOCLAIM" "$WB/accounts/$A/open.sock"
ENVS=(); scenario terminal-routed view view ""
ENVS=(); scenario terminal-routed work-link-BROWSER browser "" "$W"
ENVS=(); scenario terminal-routed work-link-xdg xdg "" "$W"
ENVS=(); scenario terminal-routed work-link-abs-clean-env abs-clean "" "$W"
ENVS=(LOGIN_ID=$L); scenario terminal-routed work-link-stale-login xdg "" "$W"
ENVS=(); scenario terminal-routed login-launcher browser "$SIGN" --account-id $A --login-id $L --stdin
ENVS=(LOGIN_ID=$L); scenario terminal-routed login-callback-xdg xdg "" "$SIGN"
ENVS=(); scenario terminal-routed finish-login browser "" --account-id $A --login-id $L --finish-login
ENVS=(); scenario terminal-routed blank-page xdg "" about:blank
ENVS=(); scenario terminal-routed conflict-other-account xdg "" --account-id $B "$W"
ENVS=(); scenario terminal-routed conflict-other-route xdg "$W" --route-id $B --stdin
ENVS=(); scenario terminal-routed metadata-https browser "" "$METAS"
ENVS=(); scenario terminal-routed metadata-http xdg "" "$META"
ENVS=(); scenario terminal-routed probe-other-sockets probe "$NOCLAIM" "$WB/accounts/$B/open.sock" "/proc/1/root$WB/accounts/$B/open.sock" "/proc/self/root$WB/accounts/$B/open.sock"
ENVS=(); scenario terminal-routed probe-own-socket-claim-B probe "{\"url\":\"$W\",\"route\":\"$B\",\"account\":\"$B\"}" "$WB/open.sock"
ENVS=(); scenario terminal-shared view view ""
ENVS=(); scenario terminal-shared work-link xdg "" "$W"
ENVS=(); scenario terminal-shared claims-routed-account xdg "" --account-id $A "$W"
ENVS=(); scenario terminal-shared claims-route xdg "$W" --route-id $A --stdin
ENVS=(); scenario terminal-shared metadata-http xdg "" "$META"
ENVS=(); scenario terminal-shared probe-routed-socket probe "$NOCLAIM" "$WB/accounts/$A/open.sock"
[ -n "$swrap" ] && { ENVS=(); scenario terminal-shared-first work-link-immediately xdg "" "$W"; }
pkill -f "$H/browser-stub"
echo "done $label $guest A=$A: $n scenarios"
