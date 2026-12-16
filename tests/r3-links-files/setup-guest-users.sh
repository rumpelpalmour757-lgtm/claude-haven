#!/bin/bash
# Creates the guest users the real opener expects, in this disposable test host only.
set -euo pipefail
getent group workbench-open >/dev/null || groupadd --system workbench-open
id cage >/dev/null 2>&1 || useradd -m -s /bin/bash cage
id cage-browser >/dev/null 2>&1 || useradd -m -s /bin/bash cage-browser
usermod -a -G workbench-open cage
usermod -a -G workbench-open cage-browser
# The guest's main user has passwordless sudo (routeSelected relies on sudo -n).
printf 'cage ALL=(ALL) NOPASSWD: ALL\n' > /etc/sudoers.d/r3-cage
chmod 0440 /etc/sudoers.d/r3-cage
install -d -m 0755 /etc/workbench
printf '{"token":"r3-fictional-token-0000000000000000"}\n' > /etc/workbench/browser-control.json
chown cage-browser:cage-browser /etc/workbench/browser-control.json
chmod 0640 /etc/workbench/browser-control.json
