#!/usr/bin/env bash
# Only a disposable CI machine, never an existing Haven instance.
set -eu -o pipefail
test "${GITHUB_ACTIONS:-}" = true
template=third_party/lima/templates/_images/debian-13.yaml
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
python3 - "$template" "$scratch" <<'PY'
import pathlib, re, sys, yaml
images = yaml.safe_load(pathlib.Path(sys.argv[1]).read_text())['images']
pinned = [i for i in images if i['arch']=='x86_64' and i.get('variant')=='genericcloud' and i.get('digest')]
if len(pinned) != 1:
    raise SystemExit('Expected one pinned Debian x64 image')
img = pinned[0]
prefix = 'https://cloud.debian.org/images/cloud/'
suffix = img['location'].removeprefix(prefix)
if not re.fullmatch(r'trixie/[0-9-]+/debian-13-genericcloud-amd64-[0-9-]+\.qcow2',suffix):
    raise SystemExit('Review changed Debian image naming')
if not re.fullmatch('sha512:[0-9a-f]{128}', img['digest']):
    raise SystemExit('Review changed Debian image checksum')
d = pathlib.Path(sys.argv[2])
(d/'path').write_text(suffix)
(d/'expected').write_text(img['digest'][7:]+'  debian.qcow2\n')
PY
cd "$scratch"
suffix=$(cat path)
for origin in https://cloud.debian.org/images/cloud https://mirrors.nju.edu.cn/debian-cdimage/cloud https://mirrors.ustc.edu.cn/debian-cdimage/cloud; do
  printf 'Debian x64 image from %s\n' "$origin"
  if curl --proto '=https' --proto-redir '=https' -fsSL --retry 1 --connect-timeout 12 --max-time 140 "$origin/$suffix" -o debian.qcow2 && sha512sum -c expected; then
    break
  fi
  rm -f debian.qcow2
done
test -s debian.qcow2 || { echo "No verified pinned Debian image available"; exit 1; }
qemu-img check -f qcow2 debian.qcow2
cat > user-data <<'CLOUD'
#cloud-config
ssh_pwauth: false
users: []
runcmd:
  - [sh, -c, '. /etc/os-release && test "$ID" = debian && test "$VERSION_ID" = 13 && test "$(uname -m)" = x86_64 && echo HAVEN_VM_BOOT_OK > /dev/ttyS0']
power_state:
  mode: poweroff
  delay: now
  timeout: 30
CLOUD
printf 'instance-id: haven-check\nlocal-hostname: vm-check\n' > meta-data
cloud-localds seed.img user-data meta-data
# The guest has neither an external network nor any host data.
timeout 360 qemu-system-x86_64 -machine q35,accel=tcg -cpu max -smp 2 -m 1536 \
  -drive file=debian.qcow2,if=virtio,format=qcow2,snapshot=on \
  -drive file=seed.img,if=virtio,format=raw,readonly=on \
  -nic none -display none -monitor none -no-reboot -serial file:boot.txt
tr -d '\r' < boot.txt | grep -Fx 'HAVEN_VM_BOOT_OK'
