#!/bin/bash
# Runs inside the routed terminal. Prints one key=value per line.
echo "uid=$(id -u)"
echo "netns=$(readlink /proc/self/ns/net)"
echo "no_new_privs=$(awk '/NoNewPrivs/{print $2}' /proc/self/status)"
sudo -n true 2>/dev/null && echo "sudo=allowed" || echo "sudo=blocked"
nsenter --net=/proc/1/ns/net true 2>/dev/null && echo "nsenter_host=allowed" || echo "nsenter_host=blocked"
for p in /run/docker.sock /var/run/docker.sock /run/podman/podman.sock /run/user/30033/bus /run/user/30033/systemd/private /run/user/30033/docker.sock /run/dbus/system_bus_socket /run/systemd/resolve/io.systemd.Resolve /run/nscd/socket /run/desktop-aaaaaaaaaaaaaaaaaaaaaaaa/bus /run/desktop-aaaaaaaaaaaaaaaaaaaaaaaa/files.sock /run/desktop-session/bus; do
  if [ -S "$p" ]; then
    python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.settimeout(2); s.connect(sys.argv[1]); print("connect=ok")' "$p" >/tmp/.r3c 2>/dev/null && r=$(cat /tmp/.r3c) || r=connect=refused
    echo "$p=socket,$r"
  elif [ -e "$p" ]; then echo "$p=$(stat -c %F "$p")"; else echo "$p=absent"; fi
done
echo "account_routes=$(ls -A /run/account-routes 2>&1 | tr '\n' ',')"
echo "account_routes_fs=$(stat -f -c %T /run/account-routes 2>&1)"
