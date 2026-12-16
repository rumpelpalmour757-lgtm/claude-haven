# R3 P0-2 (R3-LF-9) own-account and main-Desktop compatibility (test branch only)

Agent 4's check that Desktop isolation does not break what each account and
the main Desktop are supposed to keep: the controller's VNC, credentials and
file channel; the app's own session bus, keyring and file portal; uploads,
downloads, file opens and links landing in the right Desktop; an account's own
terminal reaching its own Desktop; two accounts running at once; 100
stop/start cycles; and what survives a reboot, a VM pause and an S3 suspend.
It also re-runs the LF-9 late-start case as a control and records whether a
session bus of another account is reachable.

Nothing here changes product code. `prepare.sh` copies two dump tests into a
temporary product checkout, prints the product's own guest scripts and the
exact controller commands for three fictional accounts (`ids.env`), and
removes them again. The guest then runs those scripts as the controller does:
over SSH as the work user `cage`, keys on stdin only.

## Fidelity (what each tier is and is not)
| Tier | What it is | What it is not |
|---|---|---|
| `debian13-kvm` | The official Debian 13 cloud image, booted under QEMU/KVM on a GitHub ubuntu-24.04 runner, with the product's guest scripts installed by the product's own provisioning. Reboot is a real guest reboot. | Not the VM Haven itself creates (no Lima/host app, no Haven image build), not a physical device. Pause is `QMP stop/cont`, not machine sleep. S3 is guest ACPI suspend emulated by QEMU and woken by QMP. |
| `ubuntu2204-hostsim` | The same guest scripts and cases run directly on a GitHub Ubuntu 22.04 runner with real systemd. | A simulated guest, not Debian 13, not a VM. dbus 1.12 uses abstract sockets, so bus results there do not speak for Debian 13. No reboot, pause or sleep. |

## Test doubles
- `claude-desktop` is `guest/claude-desktop-double.py`, packaged as a .deb so the controller's dpkg check passes. It opens an X window (so the session reports ready), checks its display, bus, portal, unlocked keyring and file channel, and on request uses the file portal, opens a file or a link, or runs `probe.py` from inside the Desktop. It is not Claude Desktop and does no login.
- `/usr/bin/chromium` is `guest/chromium-double.py`; it records which Desktop unit a link opened in.
- `probe.py` reports what a process can reach of every `/run/desktop-*` folder and which fictional Desktops answer on any reachable session bus. It never prints a secret or an address.

## Cases (`guest/run-compat.sh`)
T01-T02 start two accounts' Desktops with the product command; T03-T04 controller view (credentials, VncAuth + first frame over the SSH stream, file poll) and the app's own session; T05 both at once; T07 upload via portal + controller; T08 download to the workspace; T09 file open claimed by the controller; T10 link opens in the Desktop's own browser; T11 own terminal reaches own files.sock and `desktop-files --open` lands in its own Desktop, not the other; T12 other account's terminal and Desktop refused (control); T13 LF-9 late start (earlier terminal and Desktop vs a later Desktop) and bus reach; T14 stop/start one account while the other keeps its process; T15 100 cycles; T16 main Desktop unbound; T17 main Desktop bound to an account (own terminal reaches it, the other does not); T18 two uploads at once. Phases `reboot`, `pause`, `s3` re-check ownership, data, uploads and refusals.

## Not covered (未测)
Persistent-profile Desktops (account browser, CDP); terminal links to the workbench browser service (links thread); dedicated and node network scopes; real Claude Desktop and real logins; physical devices; Windows and macOS hosts.

## Run
Push to `test/r3-p0-compat*`; `.github/workflows/r3-p0-compat.yml` runs both tiers for each product commit in its matrix. Results: job log lines `R3P0|phase/case|status|detail`, `summary-<phase>.json`, artifact `r3p0-<tier>-<commit>`.

## R3-LF9-PROC probe (proc phase, workflow r3-p0-proc.yml)

One-off confirmation on real systemd (Debian 13 KVM VM), asked by the project
coordinator on 2026-12-16 20:53 UTC. Only one ordering: b's Desktop and b's
terminal first, then a's Desktop. `guest/procprobe.py` tries, from a's Desktop,
a's terminal and b's Desktop, the four /proc routes the links test session
found in emulation (runtime folder, fictional credential stand-in, session
bus, environment). Controls: both Desktops pass the normal checks, and root
sees the target processes (otherwise ERROR, never PASS). The cross-account
lifecycle matrix is the links test session's and is not repeated here.

Harness fix after run 49903222156 (test d75cb39): that run wrote the fictional
stand-in as `.credentials.json` before the Desktops started. At d3e6f7f the
product's `claude-account share` refuses to start a Desktop whose profile holds
a `.credentials.json` it cannot verify, so both starts failed (desktop_start
exit 2, no output) and PX04 reported ERROR. That was a harness error, not a
product result. From the next commit the harness writes its own
`r3p0-credential-standin.json` before the starts, writes `.credentials.json`
only once both Desktops run (PX05), removes it before they stop, and records the
start command's exit status in the start log.
