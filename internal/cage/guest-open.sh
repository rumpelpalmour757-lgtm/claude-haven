#!/bin/sh
set -eu
# A login started before an update may still carry its id in the
# environment. On the ordinary desktop it still picks the sign-in window, but
# it never decides which account a link belongs to.
login_marker="${LOGIN_ID:-}"
login=""
route=""
account=""
while [ "$#" -ge 3 ]; do
  case "$1" in
    --login-id|--account-id|--route-id) ;;
    *) exit 2 ;;
  esac
  case "$2" in ''|*[!a-f0-9]*) exit 2 ;; esac
  [ "${#2}" = 24 ] || exit 2
  case "$1" in
    --login-id) login="$2";;
    --account-id) account="$2";;
    --route-id) route="$2";;
  esac
  shift 2
done
if [ "${1:-}" = --stdin ]; then set -- "$(cat)"; fi

# Where a request's account cannot be confirmed nothing opens, not even the
# shared browser. The link stays out of the message.
undetermined() {
  echo "无法确认所属账户，请回到原桌面重试" >&2
  exit 3
}

# Print the account whose network namespace this process runs in, or nothing
# outside every account namespace. The kernel decides, not the environment.
# Fail when that cannot be read, or when two accounts' entries match. Without
# any account namespace there is nothing to belong to and nothing to read.
namespace_owner() {
  [ ! -e /run/netns ] || { [ -d /run/netns ] && [ -r /run/netns ] && [ -x /run/netns ]; } || return 1
  found=
  self_ns=
  for ns_path in /run/netns/net-*; do
    [ -e "$ns_path" ] || [ -L "$ns_path" ] || continue
    if [ -z "$self_ns" ]; then
      self_ns=$(stat -L -c %d:%i /proc/self/ns/net 2>/dev/null) && [ -n "$self_ns" ] || return 1
    fi
    entry_ns=$(stat -L -c %d:%i "$ns_path" 2>/dev/null) || return 1
    [ "$entry_ns" = "$self_ns" ] || continue
    entry=${ns_path##*/net-}
    case "$entry" in ''|*[!a-f0-9]*) return 1 ;; esac
    [ "${#entry}" = 24 ] || return 1
    [ -z "$found" ] || return 1
    found=$entry
  done
  printf '%s\n' "$found"
}

# An account with its own exit has a namespace entry.
has_namespace() {
  [ -e "/run/netns/net-$1" ] || [ -L "/run/netns/net-$1" ]
}

# Each account's opener hands the link back with --route-id from inside that
# account's namespace. Check it again here: a route that another namespace's
# process claims, or that a process outside every account namespace claims
# while the browser socket is in use, does not open. Older guests without the
# socket enter the host namespace first, where no namespace can vouch for it.
if [ -n "$route" ]; then
  [ -z "$account" ] || [ "$account" = "$route" ] || undetermined
  owner=$(namespace_owner) || undetermined
  if [ -n "$owner" ]; then
    [ "$owner" = "$route" ] || undetermined
  elif [ -S /run/workbench-browser/open.sock ]; then
    undetermined
  fi
fi

# sudo records its arguments in the system journal. Send the URL on stdin.
browser_request() {
  # Chromium already runs as cage-browser, whose sudo rules intentionally do
  # not allow running arbitrary commands (even as itself).
  if [ "$(id -un)" = cage-browser ]; then
    /usr/bin/node "$@"
  else
    sudo -u cage-browser /usr/bin/node "$@"
  fi
}

send_browser_request() {
  if [ -S /run/workbench-browser/open.sock ]; then
    printf '%s' "${2:-}" | /usr/bin/node --input-type=module -e '
import http from "node:http";
import {readFileSync} from "node:fs";
const body=JSON.stringify({url:readFileSync(0,"utf8"),login:process.argv[2],route:process.argv[3] || undefined,account:process.argv[4] || undefined});
await new Promise((resolve,reject)=>{
  const req=http.request({socketPath:"/run/workbench-browser/open.sock",path:process.argv[1],method:"POST",headers:{"Content-Type":"application/json","Content-Length":Buffer.byteLength(body)}},res=>{
    let data="";
    res.on("data",chunk=>{data+=chunk;});
    res.on("end",()=>{if(res.statusCode>=200&&res.statusCode<300)resolve();else reject(new Error(data||("HTTP "+res.statusCode)));});
  });
  req.setTimeout(30000,()=>req.destroy(new Error("opener timed out")));
  req.on("error",reject);
  req.end(body);
});
' "$1" "${3:-}" "${4:-}" "${5:-}"
    return $?
  fi
  printf '%s' "${2:-}" | browser_request --input-type=module -e '
import {readFileSync} from "node:fs";
const {token}=JSON.parse(readFileSync("/etc/workbench/browser-control.json","utf8"));
const response=await fetch("http://127.0.0.1:18500"+process.argv[1],{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},body:JSON.stringify({url:readFileSync(0,"utf8"),login:process.argv[2],route:process.argv[3] || undefined,account:process.argv[4] || undefined})});
if(!response.ok){console.error(await response.text().catch(()=>""));process.exit(1);}
' "$1" "${3:-}" "${4:-}" "${5:-}"
}

is_claude_desktop_update_url() {
  case "${1:-}" in
    *[[:space:]]*) return 1 ;;
    https://code.claude.com/*#update|https://code.claude.com:443/*#update) ;;
    *) return 1 ;;
  esac
  [ "${1#*#}" = update ] || return 1
  rest=${1#https://}
  host=${rest%%/*}
  case "$host" in
    code.claude.com|code.claude.com:443) ;;
    *) return 1 ;;
  esac
  path=${rest#"$host"}
  path=${path%%#*}
  path=${path%%\?*}
  path=${path%/}
  case "$path" in
    /docs/desktop-linux) return 0 ;;
    /docs/*/desktop-linux)
      locale=${path#/docs/}
      locale=${locale%/desktop-linux}
      case "$locale" in
        ''|*/*|*[!A-Za-z0-9-]*) return 1 ;;
        *) return 0 ;;
      esac
      ;;
  esac
  return 1
}

# Absolute opener paths skip the independent Desktop's PATH. Use the same
# per-instance MIME handlers as its xdg-open, including for browser callbacks.
# A login id left in the environment does not send the link elsewhere, and a
# runtime directory that is not this Desktop's own cannot vouch for it.
if [ -z "$route$account$login" ]; then
  case "${HOME:-}" in
    */.local/share/desktop-profiles/*/home)
      case "${1:-}" in
        http://*|https://*|claude://*)
          profile=${HOME%/home}
          [ "${XDG_RUNTIME_DIR:-}" -ef "/run/desktop-${profile##*/}" ] || undetermined
          exec /usr/bin/gio open "$1"
          ;;
      esac
      ;;
  esac
fi
case "${1:-}" in
  --desktop-update)
    [ -z "$route$account$login$login_marker" ] && [ "$#" = 1 ] || exit 2
    send_browser_request /desktop-update "" "" "" ""
    exit $?
    ;;
  --finish-login)
    [ -n "$login" ] || login=$login_marker
    [ -n "$login" ] || exit 2
    set -- /login-finish "" "$login"
    ;;
  tailscale:*)
    if [ "$(id -un)" = cage ]; then exec /usr/local/bin/tailnet --browser-return; fi
    exec sudo -n -H -u cage /usr/local/bin/tailnet --browser-return
    ;;
  claude://*)
    if [ -S /run/workbench-browser/open.sock ] && [ "$(id -un)" = cage ]; then
      printf '%s\n' "$1" | /usr/local/libexec/claude-desktop-open --stdin
    else
      printf '%s\n' "$1" | sudo -u cage /usr/local/libexec/claude-desktop-open --stdin
    fi
    # Publish focus only after the running application accepted the handoff.
    # The browser service never receives the login URL or its credentials.
    set -- /desktop-focus
    ;;
  http://*|https://*|about:blank)
    # Claude Desktop on Linux links its "Update available" button to the Linux
    # update docs. Route that click to Cage's in-app updater when connected,
    # and fall back to opening the documentation page if signaling fails.
    if [ -z "$route$account$login$login_marker" ] && [ "${XDG_RUNTIME_DIR:-}" -ef /run/desktop-session ] && is_claude_desktop_update_url "$1"; then
      update_mode=shared
      if [ -s "$XDG_RUNTIME_DIR/account-scope" ]; then
        read -r _ update_mode _ < "$XDG_RUNTIME_DIR/account-scope" || :
      fi
      if [ -S /run/workbench-browser/open.sock ]; then
        if send_browser_request /desktop-update "" "" "" "" 2>/dev/null; then
          exit 0
        fi
      elif [ "$update_mode" = node ] || [ "$update_mode" = dedicated ]; then
        if sudo -n nsenter --net=/proc/1/ns/net setpriv --reuid="$(id -u)" --regid="$(id -g)" --init-groups /usr/local/bin/xdg-open --desktop-update 2>/dev/null; then
          exit 0
        fi
      elif send_browser_request /desktop-update "" "" "" "" 2>/dev/null; then
        exit 0
      fi
    fi
    if [ -z "$route" ]; then
      owner=$(namespace_owner) || undetermined
      if [ -n "$owner" ]; then
        # A routed account's command line, terminal and desktop run inside its
        # own network namespace, net-<account>. Programs there may call
        # xdg-open by full path or with a reset environment, and may still
        # carry an earlier login id or the ordinary desktop's account marker.
        # The namespace alone decides: the account's opener, which takes only
        # https, is the only way out. A caller naming another account is
        # contradicted by it. A blank page carries nothing and opens as before.
        [ -z "$account" ] || [ "$account" = "$owner" ] || undetermined
        case "$1" in
          https://*)
            [ -x "/usr/local/lib/account-routes/$owner/open" ] || exit 2
            if [ -n "$login" ]; then
              printf '%s' "$1" | "/usr/local/lib/account-routes/$owner/open" --account-id "$owner" --login-id "$login" --stdin
            else
              printf '%s' "$1" | "/usr/local/lib/account-routes/$owner/open" --account-id "$owner" --stdin
            fi
            exit $?
            ;;
          http://*)
            echo "此账户使用专属出口，仅支持打开 https:// 链接" >&2
            exit 2
            ;;
        esac
        account=
      else
        # Outside every account namespace: the ordinary desktop, or a program
        # of an account without its own exit. An account with its own exit is
        # never opened from here, and the desktop's account marker must be
        # readable and agree with the kernel: a desktop on an account's own
        # exit runs inside that account's namespace.
        if [ -n "$account" ] && has_namespace "$account"; then undetermined; fi
        if [ -z "$account$login" ] && [ -s "${XDG_RUNTIME_DIR:-/nonexistent}/account-scope" ]; then
          { read -r scope_owner scope_mode _ < "$XDG_RUNTIME_DIR/account-scope"; } 2>/dev/null || undetermined
          case "$scope_owner" in ''|*[!a-f0-9]*) undetermined ;; esac
          [ "${#scope_owner}" = 24 ] || undetermined
          case "$scope_mode" in shared|dedicated) ;; *) undetermined ;; esac
          if has_namespace "$scope_owner"; then undetermined; fi
          [ -n "$login_marker" ] || account=$scope_owner
        fi
        [ -n "$login" ] || login=$login_marker
      fi
    fi
    if [ "$1" = about:blank ]; then
      set -- /new "$1"
    elif [ -n "$login" ]; then
      set -- /login-open "$1" "$login"
    else
      set -- /new "$1"
    fi
    ;;
  [a-z]*:*)
    # A plugin's desktop application takes the sign-in links of its schemes.
    # The link goes on stdin: sudo records its arguments in the journal.
    scheme=${1%%:*}
    case "$scheme" in
      *[!a-z0-9+.-]*) ;;
      *)
        if [ -r /usr/local/lib/desktop-apps/schemes ] && awk -v s="$scheme" '$1 == s {found = 1} END {exit !found}' /usr/local/lib/desktop-apps/schemes; then
          if [ "$(id -un)" = cage ]; then
            printf '%s' "$1" | /usr/local/bin/desktop-app-open --stdin
          else
            printf '%s' "$1" | sudo -n -H -u cage /usr/local/bin/desktop-app-open --stdin
          fi
          exit $?
        fi
        ;;
    esac
    exec /usr/local/libexec/desktop-files --open "$1"
    ;;
  *)
    # File operations belong to the desktop session, never the browser control
    # token. The host resolves them only within Cage project directories.
    exec /usr/local/libexec/desktop-files --open "${1:-}"
    ;;
esac
send_browser_request "$1" "${2:-}" "${3:-}" "$route" "$account"
