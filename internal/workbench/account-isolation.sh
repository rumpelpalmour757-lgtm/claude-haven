# What a Desktop of one account may reach of the work user's files and of
# the guest's services. Every Desktop runs as the same Linux user, so these
# systemd properties are what keeps one account's Desktop away from another
# account's credentials, cookies, exit, Desktop and link opener. The same
# list for account commands is in account-confine.py.
#
# The caller defines these functions in front of its own script. They run as
# the work user; account_isolation_root_prepare uses sudo.

# account_isolation_prepare CODE INSTANCE
# Makes the folders a Desktop keeps, so that the unit can bind them back, and
# those it covers: a folder made after the unit starts would not be covered.
# CODE is the Claude profile it keeps, or empty for none.
account_isolation_prepare() {
  local code=$1 instance=$2 data
  [[ -z $code || $code == default || $code =~ ^[0-9a-f]{24}$ ]] || return 1
  [[ -z $instance || $instance =~ ^[0-9a-f]{24}$ ]] || return 1
  for data in $(account_isolation_data_roots); do
    mkdir -p -m 0700 "$data/claude-accounts" "$data/claude-accounts-removed" "$data/desktop-archives" \
      "$data/claude-shared/backups/common" "$data/claude-shared/backups/runtime-memory"
    if [[ -n $code ]]; then mkdir -p -m 0700 "$data/claude-accounts/$code" "$data/claude-shared/backups/$code"; fi
  done
  mkdir -p -m 0700 "$HOME/.local/share/desktop-profiles"
  if [[ -n $instance ]]; then mkdir -p -m 0700 "$HOME/.local/share/desktop-profiles/$instance"; fi
}

# The account data folders, under the current name and the former one; either
# may be a link to the other.
account_isolation_data_roots() {
  local name real seen=" "
  for name in workbench cage; do
    real=$(realpath -e -- "$HOME/.local/share/$name" 2>/dev/null) || continue
    [[ -d $real && $real != *[[:space:]]* && $seen != *" $real "* ]] || continue
    seen+="$real "
    printf '%s\n' "$real"
  done
}

# account_isolation_root_prepare ACCOUNT [RUN]
# As root: the folders the exits' sockets and the account commands' own /tmp
# folders live in, so that they can be covered, and, for an account, its
# group and its own opener folder, as the confinement of the account's
# commands makes them. Nothing for the opener where this guest's browser
# service has no opener folder.
account_isolation_root_prepare() {
  local account=$1 run=${2:-/run} owner group
  [[ -z $account || $account =~ ^[0-9a-f]{24}$ ]] || return 1
  sudo install -d -m 0755 "$run/account-routes"
  # mkdir follows no link; whatever is found there is covered all the same.
  sudo mkdir -m 0711 /tmp/.workbench-accounts 2>/dev/null || :
  [[ -n $account && -d $run/workbench-browser && ! -L $run/workbench-browser ]] || return 0
  owner=$(stat -c %u "$run/workbench-browser")
  group=$(stat -c %g "$run/workbench-browser")
  [[ $owner =~ ^[0-9]+$ && $owner != 0 && $owner != "$(id -u)" && $group =~ ^[0-9]+$ ]] || return 1
  sudo sh -c 'getent group "$1" >/dev/null || groupadd --system "$1" >/dev/null 2>&1 || getent group "$1" >/dev/null' sh "wbacct-$account"
  sudo install -d -m 2750 -o "$owner" -g "$group" "$run/workbench-browser/accounts"
  sudo install -d -m 2750 -o "$owner" -g "wbacct-$account" "$run/workbench-browser/accounts/$account"
}

# account_isolation_properties KIND ACCOUNT CODE INSTANCE [RUN]
# Prints the unit properties, one Key=Value per line.
#   account  an account's own Desktop; ACCOUNT is empty while it has none
#   bound    the default Desktop, bound to ACCOUNT
#   app      a plugin's application, which belongs to no account
# CODE is the Claude profile the Desktop keeps (default, a profile ID, or
# empty for none) and INSTANCE the Desktop's own ID.
account_isolation_properties() {
  local kind=$1 account=$2 code=$3 instance=$4 run=${5:-/run}
  local uid data path name owner own keep
  uid=$(id -u) || return 1
  [[ $uid =~ ^[0-9]+$ ]] || return 1
  case $kind in account|bound|app) ;; *) return 1 ;; esac
  [[ -z $account || $account =~ ^[0-9a-f]{24}$ ]] || return 1
  [[ $kind != bound || -n $account ]] || return 1
  [[ -z $code || $code == default || $code =~ ^[0-9a-f]{24}$ ]] || return 1
  [[ -z $instance || $instance =~ ^[0-9a-f]{24}$ ]] || return 1
  # Unit properties are lists separated by spaces.
  [[ $HOME == /* && $HOME != *[[:space:]]* && $run == /* && $run != *[[:space:]]* ]] || return 1

  # These start programs outside the unit or as anyone: the user's own bus
  # and service manager, and container engines. A Desktop has a session bus
  # of its own.
  echo "InaccessiblePaths=-/run/user/$uid/bus -/run/user/$uid/systemd/private -/run/user/$uid/docker.sock -/run/user/$uid/podman/podman.sock -/run/docker.sock -/var/run/docker.sock -/run/podman/podman.sock"
  # Each account's exit is a socket here; a Desktop on its own exit runs in
  # that exit's network namespace and needs none of them.
  echo "TemporaryFileSystem=$run/account-routes:ro"
  # Each account's commands keep their temporary files, launchers and path
  # aliases there. An account's own Desktop has a private /tmp anyway.
  echo "InaccessiblePaths=-/tmp/.workbench-accounts"

  # Claude account data: only this Desktop's own profile stays.
  for data in $(account_isolation_data_roots); do
    keep=()
    [[ -z $code ]] || keep=("$code")
    account_isolation_hide "$data/claude-accounts" ${keep[@]+"${keep[@]}"}
    account_isolation_hide "$data/claude-accounts-removed"
    account_isolation_hide "$data/desktop-archives"
    keep=(common runtime-memory)
    [[ -z $code ]] || keep+=("$code")
    account_isolation_hide "$data/claude-shared/backups" "${keep[@]}"
  done
  keep=()
  [[ $kind != account || -z $instance ]] || keep=("$instance")
  account_isolation_hide "$HOME/.local/share/desktop-profiles" ${keep[@]+"${keep[@]}"}
  if [[ $kind != bound ]]; then
    # The default Desktop's own Electron profile and keyring.
    for path in "$HOME/.config/Claude" "$HOME/.cache/Claude" "$HOME/.local/share/Claude" "$HOME/.local/share/keyrings"; do
      account_isolation_hide "$path"
    done
  fi
  if [[ $kind != bound || $code != default ]]; then
    echo "InaccessiblePaths=-$HOME/.claude/.credentials.json"
  fi
  # The editor's password opens a shell outside every account.
  echo "InaccessiblePaths=-$HOME/.config/workbench/code-server.yaml -$HOME/.config/workbench/browser-password -$HOME/.config/workbench/desktop-password"

  # Other Desktops' runtime folders: display keys, viewer passwords, file
  # channels and browsers. The default Desktop stays only for the account it
  # is bound to.
  own=""
  if [[ $kind == bound ]]; then own=desktop-session; elif [[ -n $instance ]]; then own=desktop-$instance; fi
  owner=""
  if [[ -f $run/systemd/system/desktop-session.service.d/account-scope ]]; then
    read -r owner _ < "$run/systemd/system/desktop-session.service.d/account-scope" || owner=""
  fi
  for path in "$run"/desktop-*; do
    [[ -d $path && ! -L $path ]] || continue
    name=${path##*/}
    [[ $name != "$own" ]] || continue
    [[ $name != desktop-session || -z $account || $owner != "$account" ]] || continue
    echo "InaccessiblePaths=-$path"
  done

  # The link opener: the account's own folder, reachable with its group.
  if [[ $kind != app && -n $account && -d $run/workbench-browser/accounts/$account ]]; then
    echo "BindPaths=$run/workbench-browser/accounts/$account:$run/workbench-browser"
    echo "SupplementaryGroups=wbacct-$account"
  fi
  if [[ $kind != app && -n $account ]]; then
    echo "Environment=DESKTOP_ACCOUNT=$account"
  fi
}

# account_isolation_hide PATH [KEEP...]
# Covers an existing PATH with an empty read-only tmpfs; each KEEP, a folder
# inside it, is bound back.
account_isolation_hide() {
  local path=$1 keep
  shift
  [[ -d $path && ! -L $path ]] || return 0
  echo "TemporaryFileSystem=$path:ro"
  for keep in "$@"; do
    if [[ -d $path/$keep && ! -L $path/$keep ]]; then echo "BindPaths=$path/$keep"; fi
  done
}
