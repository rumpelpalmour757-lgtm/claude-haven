#!/usr/bin/env bash
# Ubuntu x86_64. Install linux-image-virtual, busybox-static, cpio and gzip.
# Use a fresh destination. Only reading the distro kernel may require sudo.
set -euo pipefail
dest=${1:?Usage: build-guest.sh OUTPUT_DIRECTORY}
mkdir -p -- "$dest"
dest=$(cd "$dest" && pwd -P)
kernel=$(printf '%s\n' /boot/vmlinuz-*-generic | sort -V | tail -n1)
[[ -f "$kernel" ]] || { echo 'No generic kernel in /boot' >&2; exit 1; }
[[ ! -e "$dest/vmlinuz" && ! -e "$dest/initramfs.cpio.gz" ]] || exit 1
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
mkdir "$root"/{bin,dev,proc}
install -m 755 "$(command -v busybox)" "$root/bin/busybox"
ln -s busybox "$root/bin/sh"
"$root/bin/busybox" sleep 0.5

cat >"$root/init" <<'INIT'
#!/bin/sh
set -eu
/bin/busybox mount -t devtmpfs devtmpfs /dev
exec </dev/ttyS0 >/dev/ttyS0 2>&1
/bin/busybox stty 115200 raw -echo
/bin/busybox mount -t proc proc /proc
echo busy >/mode
/bin/sh /worker &
while IFS= read -r mode; do
  case "$mode" in
    busy|quiet|audit)
      echo "$mode" >/mode.next
      /bin/busybox mv -f /mode.next /mode
      ;;
  esac
done
exit 1
INIT

cat >"$root/worker" <<'WORKER'
#!/bin/sh
set -eu
read -r boot </proc/sys/kernel/random/boot_id
seq=0
while :; do
  read -r mode </mode
  if [ "$mode" = audit ]; then
    # Let the same worker finish the last write before reading the file back.
    sum=$(/bin/busybox sha256sum /work.log)
    printf 'AUDIT %s\n' "${sum%% *}"
    exit 0
  fi
  seq=$((seq + 1))
  # Write in the guest only. Quiet leaves just a liveness probe.
  if [ "$mode" = busy ]; then
    printf '%s %s %s\n' "$boot" "$$" "$seq" >>/work.log
  fi
  printf 'BEAT %s %s %s %s\n' "$boot" "$$" "$seq" "$mode"
  /bin/busybox sleep 0.5
done
WORKER

chmod 755 "$root"/{init,worker}
for f in init worker; do "$root/bin/sh" -n "$root/$f"; done
set -C
(cd "$root" && find . -print0 | cpio --quiet --null -o -H newc --owner=0:0 | gzip -1) >"$dest/initramfs.cpio.gz"
if [[ -r "$kernel" ]]; then
  cat -- "$kernel" >"$dest/vmlinuz"
else
  sudo -n cat -- "$kernel" >"$dest/vmlinuz"
fi
