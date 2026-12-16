#!/bin/bash
# Usage (root): run-m6.sh <label> <wrap-template> <results.jsonl>
set -u
label=$1 wrap=$2 out=$3 H=$(cd "$(dirname "$0")" && pwd)
mk() { mkdir -p "$(dirname "$1")"; rm -f "$1"; python3 -c 'import socket,sys,os,time
s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1]); os.chmod(sys.argv[1],0o666); s.listen(8)
while True: c,_=s.accept(); c.close()' "$1" & echo $! >> /tmp/r3-m6-pids; }
: > /tmp/r3-m6-pids
for p in /run/docker.sock /run/podman/podman.sock /run/user/30033/bus /run/user/30033/systemd/private /run/user/30033/docker.sock /run/dbus/system_bus_socket /run/systemd/resolve/io.systemd.Resolve /run/nscd/socket /run/desktop-aaaaaaaaaaaaaaaaaaaaaaaa/bus /run/desktop-aaaaaaaaaaaaaaaaaaaaaaaa/files.sock /run/desktop-session/bus; do mk $p; done
[ -e /var/run/docker.sock ] || ln -s /run/docker.sock /var/run/docker.sock 2>/dev/null || true
mkdir -p /run/account-routes/aaaaaaaaaaaaaaaaaaaaaaaa; touch /run/account-routes/aaaaaaaaaaaaaaaaaaaaaaaa/browser.sock
sleep 0.5
ip netns add net-bbbbbbbbbbbbbbbbbbbbbbbb 2>/dev/null || true
script=$(sed "s|R3SENTINEL|exec /bin/bash $H/m6-probe.sh|" "$wrap")
res=$(setpriv --reuid=cage --regid=cage --init-groups env HOME=/home/cage USER=cage LOGNAME=cage bash -c "$script" 2>&1)
jq -nc --arg v "$label" --arg r "$res" --arg nb "$(ip netns exec net-bbbbbbbbbbbbbbbbbbbbbbbb readlink /proc/self/ns/net)" '{version:$v,net_b:$nb,probe:($r|split("\n")|map(select(length>0)))}' >> "$out"
kill $(cat /tmp/r3-m6-pids) 2>/dev/null; wait 2>/dev/null
rm -rf /run/docker.sock /run/podman /run/user/30033 /run/dbus/system_bus_socket /run/systemd/resolve /run/nscd /run/desktop-aaaaaaaaaaaaaaaaaaaaaaaa /run/desktop-session/bus /run/account-routes/aaaaaaaaaaaaaaaaaaaaaaaa
echo done $label
