#!/bin/bash
# Prepares a disposable Linux guest (or host-sim runner) for the R3 P0
# compatibility cases. Run as root. K holds guest/, scripts/ (the product's
# own dumped scripts) and ids.env. Fictional data only: the work user is
# "cage" as in the product, keyring keys are random per run and stay in
# K/keys (mode 0600, root only), and nothing here touches a real account.
set -euo pipefail
K=${1:?usage: bootstrap.sh K}
export DEBIAN_FRONTEND=noninteractive
# The product's guest packages (claude-desktop-install.sh and guest-setup.sh
# at the commit under test), less fonts and noVNC, plus what the harness
# itself uses: sshd for the controller's SSH path, pycryptodome for VncAuth,
# jq for results.
pkgs=(ca-certificates curl gnupg dbus dbus-x11 xauth x11-utils x11-xserver-utils
  tigervnc-standalone-server tigervnc-tools openbox gnome-keyring gcr bubblewrap socat
  openssh-client openssh-server libglib2.0-bin ibus ibus-gtk3 gir1.2-ibus-1.0 gir1.2-gtk-3.0
  python3 python3-gi python3-pil python3-xlib xsettingsd locales tzdata iproute2 iptables
  xdg-utils sudo procps util-linux python3-pycryptodome jq)
for attempt in 1 2 3; do
  if apt-get update -qq && apt-get install -y -qq --no-install-recommends "${pkgs[@]}" >/dev/null; then break; fi
  [[ $attempt == 3 ]] && { echo 'R3P0|bootstrap|ERROR|apt install failed'; exit 1; }
  sleep 10
done
id cage >/dev/null 2>&1 || useradd -m -s /bin/bash cage
printf 'cage ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/90-r3p0-cage
chmod 0440 /etc/sudoers.d/90-r3p0-cage
install -d -m 0700 "$K/ssh" "$K/keys" "$K/out"
[[ -f $K/ssh/id ]] || ssh-keygen -q -t ed25519 -N '' -C r3p0-controller -f "$K/ssh/id"
install -d -o cage -g cage -m 0700 /home/cage/.ssh
touch /home/cage/.ssh/authorized_keys
grep -qF "$(cat "$K/ssh/id.pub")" /home/cage/.ssh/authorized_keys || cat "$K/ssh/id.pub" >> /home/cage/.ssh/authorized_keys
chown cage:cage /home/cage/.ssh/authorized_keys; chmod 0600 /home/cage/.ssh/authorized_keys
systemctl enable --now ssh >/dev/null 2>&1 || systemctl start ssh || systemctl start sshd
# The guest's own settings: an empty environment file and a fictional
# browser-control file, which enables the Desktop download copier.
install -d -m 0755 /etc/workbench
touch /etc/workbench/environment
install -d -o cage -g cage -m 0755 /home/cage/r3p0-workspace
printf '{"workspace":"/home/cage/r3p0-workspace","token":"r3p0-fictional-token"}\n' > /etc/workbench/browser-control.json
chmod 0644 /etc/workbench/browser-control.json
# Test doubles: Claude Desktop as a package (the controller checks dpkg), and
# the browser a Desktop's link opener starts.
deb=$(mktemp -d)
install -d "$deb/DEBIAN" "$deb/usr/bin"
install -m 0755 "$K/guest/claude-desktop-double.py" "$deb/usr/bin/claude-desktop"
printf 'Package: claude-desktop\nVersion: 0.0.0-r3p0-test-double\nArchitecture: all\nMaintainer: r3p0 <r3p0@example.invalid>\nDescription: R3 P0 harness test double, not Claude Desktop\n' > "$deb/DEBIAN/control"
dpkg-deb --build "$deb" "$K/claude-desktop-double.deb" >/dev/null
dpkg -i "$K/claude-desktop-double.deb" >/dev/null
rm -rf "$deb"
install -m 0755 "$K/guest/chromium-double.py" /usr/bin/chromium
install -d -m 0755 /usr/local/lib/r3p0
install -m 0644 "$K/guest/probe.py" /usr/local/lib/r3p0/probe.py
install -m 0644 "$K/guest/procprobe.py" /usr/local/lib/r3p0/procprobe.py
install -d -m 1777 /usr/local/lib/r3p0/flags
# Fictional keyring keys, one per Desktop, as the controller keeps one per
# instance. They go to the start command's stdin only.
. "$K/ids.env"
for entry in ${R3P0_ACCOUNTS//,/ }; do
  IFS=: read -r _tag _acct inst _prof <<<"$entry"
  [[ -s $K/keys/$inst ]] || { od -An -N16 -tx1 /dev/urandom | tr -d ' \n' > "$K/keys/$inst"; }
done
[[ -s $K/keys/main ]] || { od -An -N16 -tx1 /dev/urandom | tr -d ' \n' > "$K/keys/main"; }
chmod 0600 "$K"/keys/*
# The product's own guest scripts, sent as the controller sends them: over
# SSH to the work user, script on stdin.
SSH=(ssh -i "$K/ssh/id" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=10 -T cage@127.0.0.1)
for _ in $(seq 1 30); do "${SSH[@]}" true 2>/dev/null && break; sleep 1; done
for f in account diag provision support; do
  if ! "${SSH[@]}" 'exec /bin/bash -s' < "$K/scripts/$f.sh" > "$K/out/bootstrap-$f.log" 2>&1; then
    echo "R3P0|bootstrap|ERROR|product script $f.sh failed (see bootstrap-$f.log)"
    tail -n 20 "$K/out/bootstrap-$f.log"
    exit 1
  fi
done
echo "R3P0|bootstrap|INFO|ready kernel=$(uname -r) dbus=$(dbus-daemon --version | head -1 | awk '{print $NF}') systemd=$(systemctl --version | head -1 | awk '{print $2}')"
