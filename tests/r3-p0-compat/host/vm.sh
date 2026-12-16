#!/bin/bash
# Boots the official Debian 13 cloud image under QEMU/KVM on a GitHub runner
# and runs the R3 P0 guest cases in it: main, then a guest reboot, a VM
# pause/continue (not machine sleep) and a guest ACPI S3 suspend with a
# QEMU wake. This is a real Debian 13 virtual machine on a cloud runner; it is
# not the VM Haven itself creates and not a physical device.
# Usage: vm.sh HARNESS_DIR SCRIPTS_DIR OUT_DIR
set -euo pipefail
H=$(cd "$1" && pwd); SC=$(cd "$2" && pwd); OUT=$3
mkdir -p "$OUT"; OUT=$(cd "$OUT" && pwd)
W=${RUNNER_TEMP:-/tmp}/r3p0vm; mkdir -p "$W"
IMG=https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2
curl -fsSL --retry 3 -o "$W/base.qcow2" "$IMG"
sha256sum "$W/base.qcow2" | cut -d' ' -f1 > "$OUT/debian-image.sha256"
qemu-img create -q -f qcow2 -b "$W/base.qcow2" -F qcow2 "$W/disk.qcow2" 16G
ssh-keygen -q -t ed25519 -N '' -C r3p0-host -f "$W/key"
cat > "$W/user-data" <<UD
#cloud-config
users:
  - name: cage
    shell: /bin/bash
    sudo: ALL=(ALL) NOPASSWD:ALL
    ssh_authorized_keys:
      - $(cat "$W/key.pub")
package_update: false
UD
printf 'instance-id: r3p0-%s\nlocal-hostname: r3p0-guest\n' "$(date +%s)" > "$W/meta-data"
cloud-localds "$W/seed.img" "$W/user-data" "$W/meta-data"
qemu-system-x86_64 -enable-kvm -cpu host -smp 4 -m 6144 -machine pc \
  -drive file="$W/disk.qcow2",if=virtio -drive file="$W/seed.img",if=virtio,format=raw \
  -netdev user,id=n0,hostfwd=tcp:127.0.0.1:2222-:22 -device virtio-net-pci,netdev=n0 \
  -global PIIX4_PM.disable_s3=0 -display none -serial file:"$OUT/console.log" \
  -qmp unix:"$W/qmp.sock",server=on,wait=off -daemonize -pidfile "$W/qemu.pid"
G=(ssh -p 2222 -i "$W/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5 cage@127.0.0.1)
qmp() { python3 "$H/host/qmp.py" "$W/qmp.sock" "$@"; }
wait_ssh() { local i; for ((i = 0; i < ${1:-120}; i++)); do "${G[@]}" true 2>/dev/null && return 0; sleep 3; done; return 1; }
fetch() { "${G[@]}" 'sudo tar -C /root/r3p0 -c out' | tar -C "$OUT" -x --strip-components=1 || :; }
guest() { "${G[@]}" "sudo R3P0_TIER=debian13-kvm R3P0_CYCLES=${R3P0_CYCLES:-100} bash /root/r3p0/guest/run-compat.sh /root/r3p0 $*"; }
wait_ssh 120 || { echo 'R3P0|vm|ERROR|guest did not answer on SSH'; tail -n 50 "$OUT/console.log"; exit 1; }
"${G[@]}" 'cloud-init status --wait >/dev/null 2>&1 || :; cat /etc/debian_version; uname -r' | sed 's/^/R3P0|vm|INFO|guest /'
tar -C "$H" -c guest ids.env | "${G[@]}" 'sudo mkdir -p /root/r3p0 && sudo tar -C /root/r3p0 -x'
tar -C "$SC" -c . | "${G[@]}" 'sudo mkdir -p /root/r3p0/scripts && sudo tar -C /root/r3p0/scripts -x'
"${G[@]}" 'sudo bash /root/r3p0/guest/bootstrap.sh /root/r3p0' || { echo 'R3P0|vm|ERROR|bootstrap failed'; fetch; exit 1; }
# R3P0_ONLY=proc: only the R3-LF9-PROC probe (r3-p0-proc.yml), no other phase.
if [[ ${R3P0_ONLY:-} == proc ]]; then
  guest proc || :
  fetch
  kill "$(cat "$W/qemu.pid")" 2>/dev/null || :
  exit 0
fi
guest main || :
fetch
# Reboot: the guest restarts; Desktops are started again by the controller.
"${G[@]}" 'sudo systemctl reboot' || :
sleep 10; wait_ssh 120 || { echo 'R3P0|vm|ERROR|guest did not come back after reboot'; exit 1; }
guest reboot || :
fetch
# Pause and continue the whole VM for 30 s (not machine sleep).
guest pids pause || :
qmp stop >/dev/null; sleep 30; qmp cont >/dev/null
wait_ssh 20 || :
guest pause || :
fetch
# Guest ACPI S3 suspend, woken by QEMU after 15 s.
guest pids s3 || :
if "${G[@]}" 'grep -qw mem /sys/power/state && grep -q deep /sys/power/mem_sleep 2>/dev/null || grep -qw mem /sys/power/state'; then
  "${G[@]}" 'sudo systemd-run --on-active=2 --unit=r3p0-suspend systemctl suspend' || :
  state=
  for _ in $(seq 1 60); do state=$(qmp query-status | python3 -c 'import json,sys; print(json.load(sys.stdin).get("status",""))'); [[ $state == suspended ]] && break; sleep 1; done
  echo "R3P0|vm|INFO|VM status before wake: ${state:-unknown}"
  if [[ $state == suspended ]]; then
    sleep 15; qmp system_wakeup >/dev/null
    wait_ssh 40 || :
    # As root: the work user cannot read the kernel's messages, so without
    # sudo this printed "-- No entries --" (run 49888669488, job 153743400131).
    "${G[@]}" 'sudo journalctl -b -k --no-pager -g "PM: suspend (entry|exit)" | tail -n 4; printf "suspend_stats success=%s fail=%s\n" "$(cat /sys/power/suspend_stats/success 2>/dev/null)" "$(cat /sys/power/suspend_stats/fail 2>/dev/null)"' | sed 's/^/R3P0|vm|INFO|guest /' || :
    guest s3 || :
  else
    echo 'R3P0|s3/S3|ERROR|the guest did not reach the suspended state'
  fi
else
  echo 'R3P0|s3/S3|SKIP|guest kernel offers no S3 (mem) state'
fi
fetch
kill "$(cat "$W/qemu.pid")" 2>/dev/null || :
