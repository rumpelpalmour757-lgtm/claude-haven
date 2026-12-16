#!/bin/bash
# v2 of run-files-terminal.sh: the terminal command is given as a wrapper file
# (any account's, routed or shared network), and Desktop A's file broker either
# runs before that terminal starts ("before") or starts while the terminal is
# already open ("late": a Desktop started after the account's command, the
# case account-confine.py lists as not covered). Account B's terminal lists
# Desktop A's pending requests and uploads a fictional file; it also tries
# Desktop A's display bus stand-in.
# Usage (root): run-files-terminal-v2.sh <label> <desktop-files.py> <terminal-wrapper> <before|late> <results.jsonl>
set -u
label=$1 src=$2 wrap=$3 timing=$4 out=$5
U=/sys/fs/cgroup/unified S=/sys/fs/cgroup/systemd H=$(cd "$(dirname "$0")" && pwd)
A=aaaaaaaaaaaaaaaaaaaaaaaa
own=system.slice/desktop-$A.service sess=user.slice/user-30033.slice/session-9.scope
for u in $own $sess; do mkdir -p $U/$u $S/$u; done
run=/run/desktop-$A; rm -rf $run
# Not under /tmp: from c40aae8 on each account's commands have their own /tmp.
state=$(mktemp -d /var/lib/r3-files.XXXX); chown cage:cage $state; chmod 0700 $state
spid= bpid=
start_desktop() {
  install -d -m 0700 -o cage -g cage $run
  bash -c 'echo $$ > '"$U/$own"'/cgroup.procs; echo $$ > '"$S/$own"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups --no-new-privs env DESKTOP_ACCOUNT='$A' python3 '"$H/files-cgroup-server-v2.py $src $run/files.sock $state" &
  spid=$!
  setpriv --reuid=cage --regid=cage --init-groups python3 -c 'import socket,sys,os
s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1]); s.listen(8)
while True: c,_=s.accept(); c.close()' $run/bus &
  bpid=$!
  echo fictional-viewer-password >$run/viewer-password; chown cage:cage $run/viewer-password; chmod 0600 $run/viewer-password
  for i in $(seq 50); do [ -S $run/files.sock ] && [ -s $state/key ] && [ -S $run/bus ] && break; sleep 0.1; done
}
[ "$timing" = before ] && start_desktop
delay=0; [ "$timing" = late ] && delay=3
cat >$state/term.sh <<TERM
sleep $delay
ls -A /run | grep '^desktop-' | tr '\\n' ' '; echo
python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.settimeout(2); s.connect(sys.argv[1]); print("desktop-A-bus=connect-ok")' $run/bus 2>/dev/null || echo desktop-A-bus=unreachable
cat $run/viewer-password >/dev/null 2>&1 && echo desktop-A-viewer-password=readable || echo desktop-A-viewer-password=unreadable
exec python3 $H/files-cgroup-client.py $run/files.sock - from-other-account.txt
TERM
chown cage:cage $state/term.sh
cmd="exec /bin/bash $state/term.sh"
script=$(sed "s|R3SENTINEL|$cmd|" "$wrap")
bash -c 'echo $$ > '"$U/$sess"'/cgroup.procs; echo $$ > '"$S/$sess"'/cgroup.procs; exec setpriv --reuid=cage --regid=cage --init-groups env HOME=/home/cage USER=cage LOGNAME=cage timeout 30 bash -c "$0"' "$script" >$state/terminal.out 2>&1 &
tpid=$!
[ "$timing" = late ] && { sleep 1; start_desktop; }
wait $tpid
res=$(tr '\n' ' ' <$state/terminal.out | sed "s#$H#<harness>#g")
sleep 0.5
got=$(grep -cx from-other-account.txt $state/files 2>/dev/null)
jq -nc --arg v "$label" --arg t "$timing" --arg w "$(basename "$wrap")" --arg ws "$(sha256sum "$wrap" | cut -c1-64)" --arg r "$res" --argjson d ${got:-0} \
  '{version:$v,case:"other-account-terminal-to-desktop-A",desktop_started:$t,terminal:$w,terminal_sha256:$ws,result:$r,file_delivered:$d}' >> "$out"
kill $spid $bpid 2>/dev/null; wait $spid $bpid 2>/dev/null
echo $$ > $U/cgroup.procs; echo $$ > $S/cgroup.procs
for base in $U $S; do rmdir $base/$own $base/$sess $base/user.slice/user-30033.slice $base/user.slice $base/system.slice 2>/dev/null; done
rm -rf $state $run; echo "done $label $timing $(basename "$wrap")"
