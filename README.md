# Local window-ownership checks

Independent observation scripts. They answer one question: which local user
owns the window the operator is looking at. No product code lives here.

- `windows/observe.ps1`, `macos/observe.swift`: read-only observers. They print
  roles (A / B / other), never user names, SIDs, UIDs, titles or home paths.
- `windows/calibrate.ps1`, `macos/calibrate.sh`: self-check of the observers on
  throwaway CI machines, with a small probe app and made-up files.

CI logs print progress only. Results are encrypted before they are uploaded.
Hosted machines are not a replacement for real devices.
