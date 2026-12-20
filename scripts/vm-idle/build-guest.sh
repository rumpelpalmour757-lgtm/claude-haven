#!/usr/bin/env bash
# Ubuntu x86_64. Install linux-image-virtual, busybox-static, cpio and gzip.
# Use a fresh destination. Only reading the distro kernel may require sudo.
set -euo pipefail
dest=${1:?Usage: build-guest.sh OUTPUT_DIRECTORY [--disk]}
[[ $# == 1 || ( $# == 2 && $2 == --disk ) ]] || exit 2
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

# Only the long test attaches a drive. The ordinary guests still need
# neither a block device nor any modules. Resolve the image's kernel here,
# since the hosted runner may itself be booted on a different kernel.
if [[ ${2:-} == --disk ]]; then
  release=${kernel#/boot/vmlinuz-}
  : >"$root/load-disk"
  for driver in virtio_pci virtio_blk; do
    modprobe --set-version "$release" --show-depends "$driver"
  done | awk '$1 == "insmod" && !seen[$2]++ { print $2 }' >"$root/modules"
  i=0
  while read -r module; do
    ((++i))
    case "$module" in
      *.ko.zst) zstd -dc "$module" ;;
      *.ko.xz) xz -dc "$module" ;;
      *.ko.gz) gzip -dc "$module" ;;
      *.ko) cat "$module" ;;
      *) echo 'Unknown kernel module compression' >&2; exit 1 ;;
    esac >"$root/$i.ko"
    printf '/bin/busybox insmod /%d.ko\n' "$i" >>"$root/load-disk"
  done <"$root/modules"
  rm "$root/modules"
fi

cat >"$root/init" <<'INIT'
#!/bin/sh
set -eu
/bin/busybox mount -t devtmpfs devtmpfs /dev
exec </dev/ttyS0 >/dev/ttyS0 2>&1
/bin/busybox stty 115200 raw -echo
/bin/busybox mount -t proc proc /proc
if [ -f /load-disk ]; then
  . /load-disk
  attempts=0
  until [ -b /dev/vda ]; do
    attempts=$((attempts + 1))
    [ "$attempts" -lt 100 ] || exit 1
    /bin/busybox sleep 0.1
  done
fi
echo busy >/mode
/bin/sh /worker &
while IFS= read -r mode; do
  case "$mode" in
    probe-*)
      # Opt-in scale test. Keep the ordinary idle and disk guests unchanged.
      if [ ! -f /probe.bin ]; then
        /bin/busybox dd if=/dev/zero of=/probe.bin bs=65536 count=4 2>/dev/null
      fi
      hash=$(/bin/busybox sha256sum /probe.bin)
      printf 'PROBE %s %s\n' "$mode" "${hash%% *}"
      ;;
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
if [ -f /load-disk ]; then
  read -r marker </dev/vda
  case "$marker" in HAVEN-A|HAVEN-B) ;; *) exit 1 ;; esac
  exec 3>/dev/vda
  printf '%s\n' "$marker" >&3
fi
seq=0
while :; do
  read -r mode </mode
  if [ "$mode" = audit ]; then
    # Let the same worker finish the last write before reading the file back.
    if [ -f /load-disk ]; then
      exec 3>&-
      /bin/busybox sync
    fi
    sum=$(/bin/busybox sha256sum /work.log)
    printf 'AUDIT %s\n' "${sum%% *}"
    exit 0
  fi
  seq=$((seq + 1))
  # Write in the guest only. Quiet leaves just a liveness probe.
  if [ "$mode" = busy ]; then
    printf '%s %s %s\n' "$boot" "$$" "$seq" >>/work.log
    if [ -f /load-disk ]; then
      printf '%s %s %s\n' "$boot" "$$" "$seq" >&3
      /bin/busybox sync
    fi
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
