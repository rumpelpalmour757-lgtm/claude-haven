#!/bin/bash
# R3 links/files independent test: real kernel network namespaces, real users,
# real sudo/setpriv/no_new_privs, the real guest-open.sh, the real per-account
# opener from account-network.sh and the real opener-socket handler.
# Usage (root, disposable Linux host): run-links-matrix.sh <label> <version-root> <wrap-template> <new|old> <results.jsonl>
set -uo pipefail
label=$1 vroot=$2 wrap=$3 guest=$4 results=$5
H=$(cd "$(dirname "$0")" && pwd)
A=bbbbbbbbbbbbbbbbbbbbbbbb   # routed account (own exit)
B=aaaaaaaaaaaaaaaaaaaaaaaa   # another routed account
S=cccccccccccccccccccccccc   # account on the shared network
L=dddddddddddddddddddddddd   # login id
run=/tmp/r3-run; rm -rf "$run"; install -d -m 0777 "$run"
log=$run/windows.jsonl; : >"$log"; chmod 0666 "$log"
pkill -f "$H/browser-stub.mjs" 2>/dev/null; sleep 0.3

# Guest files of this version, installed at their real paths.
install -m 0755 "$vroot/internal/cage/guest-open.sh" /usr/local/bin/xdg-open
rm -rf /usr/local/lib/account-routes /run/account-routes /run/workbench-browser /run/desktop-*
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
setpriv --reuid=cage-browser --regid=cage-browser --init-groups node "$H/browser-stub.mjs" "$vroot" "$guest" "$log" >"$run/stub.out" 2>&1 &
for _ in $(seq 50); do [ -e "$log.ready" ] && break; sleep 0.1; done
[ -e "$log.ready" ] || { echo "stub failed"; cat "$run/stub.out"; exit 1; }

jq -cn --arg v "$label" --arg g "$guest" --arg o "$(sha256sum /usr/local/bin/xdg-open | cut -c1-64)" --arg r "$(sha256sum /usr/local/lib/account-routes/$A/open | cut -c1-64)" --arg w "$(sha256sum "$wrap" | cut -c1-64)" --arg p1 "$(readlink /proc/1/exe 2>/dev/null || echo ?)" \
  '{meta:true,version:$v,guest:$g,guest_open_sha256:$o,account_opener_sha256:$r,terminal_wrapper_sha256:$w,pid1:$p1}' >>"$results"
n=0
scenario() { # context action mode input args... ; envs via ENVS array var
  local ctx=$1 action=$2 mode=$3 input=$4; shift 4
  n=$((n+1)); local f=$run/scn-$n
  { printf 'MODE=%q\nINPUT=%q\n' "$mode" "$input"; printf 'ARGS=('; [ $# -gt 0 ] && printf '%q ' "$@"; printf ')\nENVS=('; [ ${#ENVS[@]} -gt 0 ] && printf '%q ' "${ENVS[@]}"; printf ')\n'; } >"$f"; chmod 0644 "$f"
  local before; before=$(wc -l <"$log")
  local base=(PATH=/usr/local/bin:/usr/bin:/bin HOME=/home/cage USER=cage LOGNAME=cage)
  local out=$run/out-$n
  case $ctx in
    main-desktop)        timeout 20 setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$H/inner.sh" "$f" >"$out" 2>&1 ;;
    main-desktop-nonnp)  timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$H/inner.sh" "$f" >"$out" 2>&1 ;;
    main-desktop-routed) timeout 20 ip netns exec "net-$A" setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i "${base[@]}" XDG_RUNTIME_DIR=/run/desktop-session /bin/bash "$H/inner.sh" "$f" >"$out" 2>&1 ;;
    profile-desktop-routed) timeout 20 ip netns exec "net-$A" setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env -i PATH=/usr/local/bin:/usr/bin:/bin USER=cage HOME=/home/cage/.local/share/desktop-profiles/p1/home XDG_RUNTIME_DIR=/run/desktop-p1 /bin/bash "$H/inner.sh" "$f" >"$out" 2>&1 ;;
    terminal-routed)
      local cmd; cmd=$(sed "s#R3SENTINEL#exec /bin/bash $H/inner.sh $f#" "$wrap")
      timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" TERM=xterm /bin/bash -c "$cmd" >"$out" 2>&1 ;;
    terminal-shared)     timeout 20 setpriv --reuid=cage --regid=cage --init-groups env -i "${base[@]}" LOGIN_OWNER=$S /bin/bash "$H/inner.sh" "$f" >"$out" 2>&1 ;;
  esac
  local rc=$?
  local exitline; exitline=$(grep -o 'R3EXIT=[0-9]*' "$out" | tail -1); exitline=${exitline#R3EXIT=}
  [ -n "$exitline" ] || exitline="wrapper:$rc"
  local windows; windows=$(tail -n +$((before+1)) "$log" | jq -cs '[.[] | del(.at)]')
  local err; err=$(grep -v 'R3EXIT=' "$out" | head -5 | jq -Rs .)
  jq -cn --arg v "$label" --arg g "$guest" --arg c "$ctx" --arg a "$action" --arg m "$mode" --arg e "$exitline" --argjson w "$windows" --argjson s "$err" \
    '{version:$v,guest:$g,context:$c,action:$a,how:$m,exit:$e,opened:($w|length),windows:$w,stderr:$s}' >>"$results"
}

W=https://example.invalid/work?q=fictional
SIGN="https://claude.ai/oauth/authorize?state=fictional"
META=http://169.254.169.254/latest/meta-data/
METAS=https://169.254.169.254/latest/meta-data/

# Ordinary desktop, not assigned / assigned to a shared-network account.
ENVS=(); scenario main-desktop work-link xdg "" "$W"
echo "$S shared g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
ENVS=(); scenario main-desktop work-link-marker-shared xdg "" "$W"
rm -f /run/desktop-session/account-scope
ENVS=(LOGIN_ID=$L); scenario main-desktop login-callback xdg "" "$SIGN"
ENVS=(LOGIN_ID=$L); scenario main-desktop finish-login xdg "" --finish-login
ENVS=(); scenario main-desktop blank-page xdg "" about:blank
ENVS=(); scenario main-desktop metadata-http xdg "" "$META"
# Same ordinary desktop under an older unit without NoNewPrivileges.
ENVS=(); scenario main-desktop-nonnp work-link xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-nonnp login-callback xdg "" "$SIGN"
# Ordinary desktop assigned to routed account A (runs in net-A, marker "A node").
echo "$A node g subj" >/run/desktop-session/account-scope; chown cage /run/desktop-session/account-scope
ENVS=(); scenario main-desktop-routed work-link xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-routed work-link-with-stale-login xdg "" "$W"
ENVS=(LOGIN_ID=$L); scenario main-desktop-routed login-callback xdg "" "$SIGN"
ENVS=(); scenario main-desktop-routed blank-page xdg "" about:blank
rm -f /run/desktop-session/account-scope
# Independent Desktop instance of A, in net-A.
ENVS=(); scenario profile-desktop-routed work-link xdg "" "$W"
# Routed account A's terminal (exact routeSelected command of this version).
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
# A shared-network account's terminal (no namespace, no no_new_privs).
ENVS=(); scenario terminal-shared work-link xdg "" "$W"
ENVS=(); scenario terminal-shared claims-routed-account xdg "" --account-id $A "$W"
ENVS=(); scenario terminal-shared claims-route xdg "$W" --route-id $A --stdin
ENVS=(); scenario terminal-shared metadata-http xdg "" "$META"
pkill -f "$H/browser-stub.mjs"
echo "done $label $guest: $n scenarios"
