# R3 performance, stability and compatibility harness (test branch only)

Measures the packages that the project's own CI already built. Nothing here
builds, signs, publishes, or changes business code. Data is fictional: test
accounts are named "Fictional <label>", passwords are random per run, and the
recovery key returned by account creation is never written anywhere.

## Pieces
- `plan.json` – versions under test (label, full commit, CI run id, optional expected SHA-256 per platform), scale (`small`/`full`), platforms, scenario filter.
- `fetch-packages.mjs` – downloads each version's package from its CI run, refuses a run built from another commit, checks the package against that build's `SHA256SUMS` (and the expected SHA-256 when given), writes `packages.json`.
- `suite.mjs` – installs each version on this machine and runs every scenario, interleaved A B B A (or A A with one version, which gives the noise level), so before/after numbers come from the same machine under the same load.
- `harness.mjs` – backend scenarios through the same local HTTP API the window uses:
  - `lifecycle --count N`: start, create/unlock the test account, write progress, check the previous cycle's progress survived, stop; time, CPU, peak memory of all app processes, disk growth, leftovers.
  - `ab --switches N --seed S`: two account environments in one home. A stays unlocked with a background task writing progress every 1.5 s; B is locked/unlocked, closed/reopened or force-killed in random order; then the roles swap. After every step A's login, progress, processes and files must be unchanged, cross-cookies must be refused, locked access must be refused. Any violation is saved with the seed (replay command in the summary).
  - `kill --count N --seed S`: force-kill the backend at random points (idle, after a write, during start); the next start must reach a usable unlocked account with the last acknowledged progress.
  - `soak --minutes M`: poll every 5 s, write every minute; memory/handle/thread slopes per process.
- `gui.mjs` – native windows:
  - `win-smoke-loop`: `NativeCage.exe --smoke-test` N times (window, WebView2 workbench, native bridge, backend stop); wall time, backend up/down time, CPU, peak memory, WebView2 and backend leftovers after exit.
  - `win-gui-ab`: window A stays open with a background progress task while window B opens/closes N times; A's window must stay responsive and its login, progress, backend and files unchanged; then roles swap (main profile ⇄ independent account environment).
  - `win-kill`: kill the window process at random points during start; the next open must succeed and nothing may be left over.
  - `linux-smoke-loop`: `cage-desktop --smoke-test` N times against one controller, WebKit storage written once and checked every later run.

## Run (CI)
Push to a `test/r3-perf-*` branch. `.github/workflows/r3-perf-stability.yml` runs Linux (Ubuntu 22.04 and 24.04 hosts), the Linux VM boot test with `-v` per version, Windows Server 2025/2022 and macOS 15 (Apple Silicon and Intel) runners. Results: artifacts `r3-results-*`.

## Run (by hand)
```
node tests/r3-perf/harness.mjs lifecycle --backend <cage or ncage.exe> --prefix <install dir> --count 100 --out results --label baseline
node tests/r3-perf/harness.mjs ab --backend ... --prefix ... --switches 100 --seed 1001 --out results --label baseline
node tests/r3-perf/harness.mjs kill --backend ... --prefix ... --count 30 --seed 1002 --out results --label baseline
node tests/r3-perf/harness.mjs soak --backend ... --prefix ... --minutes 30 --out results --label baseline
node tests/r3-perf/gui.mjs win-smoke-loop --app <install dir> --count 100 --out results --label baseline
```

## What these runs are not
GitHub-hosted runners are cloud virtual machines: Windows Server 2022/2025, macOS 15 VMs. They are not Windows 11 PCs or real Macs; real-machine columns stay "not tested" until an authorised dedicated device runs this harness. Pausing a VM is not machine sleep. Click-to-paint latency inside the WebView is measured separately.
