#!/bin/bash
# Usage (root): run-files-cgroup.sh <label> <desktop-files.py> <results.jsonl>
# Builds real cgroup v2 + name=systemd v1 units, runs the version's FileServer
# as cage inside desktop-aaaa.service and connects from cage processes placed
# in other units. Cleans up its cgroups afterwards.
set -u
label=$1 src=$2 out=$3
U=/sys/fs/cgroup/unified S=/sys/fs/cgroup/systemd
H=$(cd "$(dirname "$0")" && pwd)
units=(system.slice/desktop-aaaaaaaaaaaaaaaaaaaaaaaa.service system.slice/desktop-aaaaaaaaaaaaaaaaaaaaaaaa.service/app system.slice/desktop-bbbbbbbbbbbbbbbbbbbbbbbb.service system.slice/cage-claude-desktop.service system.slice/desktop-operation.service user.slice/user-30033.slice/session-3.scope user.slice/user-30033.slice/user@30033.service/app.slice/run-r3.service system.slice/sshd.service)
for u in "${units[@]}"; do mkdir -p "$U/$u" "$S/$u"; done
state=$(mktemp -d /tmp/r3-files.XXXX); chown cage:cage "$state"; chmod 0700 "$state"
sock=$state/files.sock
place() { echo "$2" > "$U/$1/cgroup.procs"; echo "$2" > "$S/$1/cgroup.procs"; }
own=system.slice/desktop-aaaaaaaaaaaaaaaaaaaaaaaa.service
bash -c 'echo $$ > '"$U/$own"'/cgroup.procs; echo $$ > '"$S/$own"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups python3 '"$H/files-cgroup-server.py $src $sock $state" &
spid=$!
for i in $(seq 50); do [ -s "$state/key" ] && [ -S "$sock" ] && break; sleep 0.1; done
key=$(cat "$state/key")
case_run() { # name unit user nnp
  local name=$1 unit=$2 user=$3 nnp=$4 res
  local np=(); [ "$nnp" = yes ] && np=(--no-new-privs)
  res=$(bash -c 'echo $$ > '"$U/$unit"'/cgroup.procs; echo $$ > '"$S/$unit"'/cgroup.procs; exec setpriv --reuid='"$user"' --regid='"$user"' --init-groups '"${np[*]}"' python3 '"$H/files-cgroup-client.py $sock $key $name.txt" 2>&1)
  sleep 0.5
  local got=$(grep -cx "$name.txt" "$state/files" 2>/dev/null)
  jq -nc --arg v "$label" --arg c "$name" --arg unit "/$unit" --arg u "$user" --arg r "$res" --argjson planted "${got:-0}" '{version:$v,case:$c,peer_cgroup:$unit,peer_user:$u,result:$r,file_delivered:$planted}' >> "$out"
}
case_run same-unit "$own" cage yes
case_run own-child "$own/app" cage yes
case_run other-desktop system.slice/desktop-bbbbbbbbbbbbbbbbbbbbbbbb.service cage yes
case_run legacy-default-desktop system.slice/cage-claude-desktop.service cage yes
case_run desktop-operation system.slice/desktop-operation.service cage yes
case_run ssh-session user.slice/user-30033.slice/session-3.scope cage no
case_run user-manager user.slice/user-30033.slice/user@30033.service/app.slice/run-r3.service cage yes
case_run other-uid-root "$own" root no
# Can an NNP process of another Desktop move itself into this Desktop's unit?
mv=$(bash -c 'echo $$ > '"$U"'/system.slice/desktop-bbbbbbbbbbbbbbbbbbbbbbbb.service/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups --no-new-privs bash -c "echo \$\$ > '"$U/$own"'/cgroup.procs && echo moved || echo refused; sudo -n true 2>/dev/null && echo sudo-ok || echo sudo-blocked"' 2>&1 | tr '\n' ' ')
jq -nc --arg v "$label" --arg r "$mv" '{version:$v,case:"nnp-self-move-into-unit",result:$r}' >> "$out"
jq -nc --arg v "$label" --arg o "$(cat $state/own-cgroup)" --arg sha "$(sha256sum "$src" | cut -d" " -f1)" '{version:$v,meta:true,server_own_cgroup:$o,desktop_files_sha256:$sha}' >> "$out"
kill $spid 2>/dev/null; wait $spid 2>/dev/null
# move ourselves back and remove the test cgroups (deepest first)
echo $$ > $U/cgroup.procs; echo $$ > $S/cgroup.procs
for base in $U $S; do for u in $(printf '%s\n' "${units[@]}" | awk '{print length, $0}' | sort -rn | cut -d' ' -f2-); do rmdir "$base/$u" 2>/dev/null; done; rmdir $base/user.slice/user-30033.slice/user@30033.service/app.slice $base/user.slice/user-30033.slice/user@30033.service $base/user.slice/user-30033.slice $base/user.slice $base/system.slice 2>/dev/null; done
rm -rf "$state"
echo "done $label"
