#!/bin/bash
# Usage (root): run-files-terminal.sh <label> <desktop-files.py> <wrap-template> <results.jsonl>
# Desktop A's file broker listens on /run/desktop-<A>/files.sock inside unit
# desktop-<A>.service. Account B's routed terminal (real wrapAccountNamespace
# output for B, run as cage from an SSH-like session scope) lists the pending
# requests and uploads a fictional file.
set -u
label=$1 src=$2 wrap=$3 out=$4
U=/sys/fs/cgroup/unified S=/sys/fs/cgroup/systemd H=$(cd "$(dirname "$0")" && pwd)
A=aaaaaaaaaaaaaaaaaaaaaaaa B=bbbbbbbbbbbbbbbbbbbbbbbb
own=system.slice/desktop-$A.service sess=user.slice/user-30033.slice/session-9.scope
for u in $own $sess; do mkdir -p $U/$u $S/$u; done
run=/run/desktop-$A; install -d -m 0700 -o cage -g cage $run
state=$(mktemp -d /tmp/r3-files.XXXX); chown cage:cage $state; chmod 0700 $state
ip netns add net-$B 2>/dev/null || true
bash -c 'echo $$ > '"$U/$own"'/cgroup.procs; echo $$ > '"$S/$own"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups --no-new-privs python3 '"$H/files-cgroup-server.py $src $run/files.sock $state" &
spid=$!
for i in $(seq 50); do [ -S $run/files.sock ] && [ -s $state/key ] && break; sleep 0.1; done
cmd="exec python3 $H/files-cgroup-client.py $run/files.sock - from-account-b.txt"
script=$(sed "s|R3SENTINEL|$cmd|" "$wrap")
res=$(bash -c 'echo $$ > '"$U/$sess"'/cgroup.procs; echo $$ > '"$S/$sess"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups env HOME=/home/cage USER=cage LOGNAME=cage bash -c "$0"' "$script" 2>&1 | tr '\n' ' ')
sleep 0.5
got=$(grep -cx from-account-b.txt $state/files 2>/dev/null)
netns=$(bash -c 'echo $$ > '"$U/$sess"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups bash -c "$0"' "$(sed "s|R3SENTINEL|exec readlink /proc/self/ns/net|" "$wrap")" 2>&1)
jq -nc --arg v $label --arg r "$res" --arg ns "$netns" --arg want "$(ip netns exec net-$B readlink /proc/self/ns/net)" --argjson d ${got:-0} '{version:$v,case:"account-B-routed-terminal-to-desktop-A-files-sock",result:$r,terminal_netns:$ns,net_b:$want,file_delivered:$d}' >> $out
kill $spid; wait $spid 2>/dev/null
echo $$ > $U/cgroup.procs; echo $$ > $S/cgroup.procs
for base in $U $S; do rmdir $base/$own $base/$sess $base/user.slice/user-30033.slice $base/user.slice $base/system.slice 2>/dev/null; done
rm -rf $state $run; echo done $label
