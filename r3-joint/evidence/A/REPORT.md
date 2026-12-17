# Batch A independent acceptance report (joint-a)

## Earliest verified conclusion

- **First failing version:** PR22, full commit `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` (`internal/cage/desktop-downloads.py` SHA-256 `bd935db5b0cd099cf2b30562e7449c374fd0c6e4b48d2ba3bb8ec594b52209f4`). TARGET `8c552b1a10fd3d20bd894a5322255b8cd3133def` (SHA-256 `8c3b6342ceafa4cad1ba78fc8a9d460fccd03c47117158f47193515dc3041ba3`) did **not** fail any executed case.
- **User loss:** a complete, retryable source download is deleted **before** the state write-back succeeds and before any product is exported. After restart the record can still be listed, but `retryable=False`; `retry()` raises `ValueError('完整下载源文件不可用，请重新下载')`; no product file exists. In the supplied checker PR22 retained the source in only 1/6 groups; the other five groups lost it.
- **Shortest replay (3 steps):**
  1. Stage one complete failed/retryable source plus 50 saved records (51 total).
  2. Call `Downloads.persist()` while `Path.replace` raises `OSError(ENOSPC)` (simulated write-back failure).
  3. Observe source directory removed before the replace; restart `Downloads`, observe `retryable=False`, `retry()` fails, product absent.
  Fastest one-command reproduction: `python3 -I check_downloads.py "$PR22"` -> `source preservation 1/6`, exit 1. Full restart/export replay: `python3 -I tests/independent_a_tests.py restart51 --target .../copies/target --pr22 .../copies/pr22`.
- **First unrecoverable step:** PR22 `persist()` eviction calls `_remove_staging_dir(key)` / `shutil.rmtree(...)` **before** `state.tmp` is opened/renamed (`desktop-downloads.py` PR22 lines 193–206, helper lines 166–177). For unreadable/oversized/missing manifests or 101 historical records, `__init__` calls `_prune_orphaned_staging_dirs()` (line 162) and removes the source before the user can act.
- **Suggested owner:** Gemini / PR22 downloads-and-integration line, i.e. the author/maintainer of `_prune_orphaned_staging_dirs`, `_remove_staging_dir` and the eviction branch of `persist()`. Path-reuse observations are constructed anomalies; route to the same owner, with Claude/Duet only as account-isolation reviewers.

## Supplied checker, independently rerun

| Version | Full commit | Six groups (valid / truncated / missing / oversize / history-51 / history-51-write-failure) | Exit | Elapsed | Log |
|---|---|---|---:|---:|---|
| TARGET | `8c552b1a10fd3d20bd894a5322255b8cd3133def` | retained `True/True/True/True/True/True`; `source preservation 6/6` | 0 | 620 ms | `logs/baseline-target.stdout.txt` |
| PR22 | `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` | retained `True/False/False/False/False/False`; `source preservation 1/6` | 1 | 456 ms | `logs/baseline-pr22.stdout.txt` |

Both printed code SHA-256 values match the pre-supplied expected values. The historical 6/6 and 1/6 results were rechecked, not assumed.

## Result table

| Version / full commit | System / evidence type | Input command | Seed / order | Expected vs actual | Count | Source and product SHA-256 | Log path | Owner |
|---|---|---|---|---|---:|---|---|---|
| TARGET `8c552b1a…33def` | WSL Python 3.12, supplied static+retention checker | `python3 -I check_downloads.py "$TARGET"` | fixed 6-case order in tool | 6/6 retained; actual 6/6 | 6 | code `8c3b6342…3041ba3` | `logs/baseline-target.stdout.txt` | TARGET baseline |
| PR22 `ba24d15f…753d` | WSL Python 3.12, supplied checker | `python3 -I check_downloads.py "$PR22"` | fixed 6-case order in tool | expected 6/6; actual 1/6, five sources deleted | 6 | code `bd935db5…209f4` | `logs/baseline-pr22.stdout.txt` | Gemini/PR22 |
| TARGET / PR22 | WSL Python 3.12, independent restart+publish+retry (write-back failure at record 51) | `python3 -I tests/independent_a_tests.py restart51 --target … --pr22 …` | S0→S4: setup, failed persist, restart under fault, fault-cleared retry, restart verify | TARGET source retained with unchanged hash; product byte-identical; listed after restart, retry succeeded, final listed=false after eviction. PR22 source deleted at S1; product absent; listed=true but retryable=false; retry raises | 2 | TARGET source/product `49109ce9cb3c9fb2b2f3789997c71cef6272d14989e3ef510529f2b7f0a05a37`; PR22 source before `d1f77d5ea78a5a32f6fd48527a6dd72a5c3cff2bf13b67d0c4913161d176e95e`, product `null` | `logs/restart51.log`, `artifacts/restart51-target.json`, `artifacts/restart51-pr22.json` | Gemini/PR22 |
| TARGET / PR22 | WSL Python 3.12, boundary matrix | `python3 -I tests/independent_a_tests.py boundary …` | 49/50/51 × 4 oldest states; 99/100/101 × 4; 51 × missing/truncated/oversize/unreadable/write-failure/disk-full/permission | TARGET 32/32 source retained. PR22 24 failures: all 51/99/100 states, all 101 states, and missing/truncated/oversize/unreadable/write-failure/disk-full/permission | 64 | per-case hashes in `artifacts/boundary-cases.json` | `logs/boundary.log`, `results/boundary-summary.json`, `results/compact-summary.txt` | Gemini/PR22 |
| TARGET / PR22 | WSL Python 3.12, A/B interleave, synthetic inotify cancel pipe and real `retry()` | `python3 -I tests/independent_a_tests.py cross …` | A paused→B publishes→resume A cancel/retry; then B paused→A publishes→resume B; then constructed path reuse | Publisher product/task intact in both orders. PR22 paused role's cancel staging dir deleted; retry source intact. Constructed path reuse: B file deleted by A cleanup (not normal flow) | 6 | A payload `596fb433…d087`, B payload `28ff4c0c…fc135`; path-reuse A `a6525326…505e`, B `487ffaa1…29d5` | `logs/cross.log`, `artifacts/cross-cases.json` | Gemini/PR22; isolation reviewers for path reuse |
| TARGET / PR22 | WSL Python 3.12, self-created child killed with SIGKILL; separate from simulation | `python3 -I tests/independent_a_tests.py kill …` | kill at stage-written, product-written/unwritten-record, pre-cleanup; then restart and repeat retry/cancel | No wrong product in 6/6. PR22 cleanup case lost source after recovery (before hash `a32fa8d2…f3e2ef`, after `null`) while product remained correct; duplicated export at product kill point (2 copier calls) in both versions | 6 | kill payload `a32fa8d20b9c71355eabd67a532233ae6c4ca5c73809b0d438736c7f39f3e2ef` | `logs/kill.log`, `artifacts/kill-cases.json`, `logs/kill-*-child.log` | Gemini/PR22 for cleanup loss; duplicate export needs product decision |

All case counts, failures and skips are in `results/*-summary.json`. Total executed cases: 90 (12 supplied checker + 2 restart + 64 boundary + 6 cross + 6 process-kill). Skips: 0. No product file was edited; no real Downloads directory, account, key, or host permission/disk state was touched. Disk-full/permission failures used injected `OSError`/`PermissionError`; only self-created child processes were killed. Evidence was snapshotted in persistent fixture directories before any manager cleanup.

## Key evidence details

- PR22 restart51 S1: source exists at S0 with SHA-256 `d1f77d5ea78a5a32f6fd48527a6dd72a5c3cff2bf13b67d0c4913161d176e95e`; after patched `persist()` it is absent; manifest SHA-256 remains `11e37e53af976e2bae2db42c33f689208d9a0517860483ef0aeb0bc19b82cb82`; `state.tmp` remains. After restart the record is still listed, `retryable=false`, product `null`.
- TARGET restart51 S3: after fault cleared, `retry()` succeeds; product SHA-256 equals source `49109ce9cb3c9fb2b2f3789997c71cef6272d14989e3ef510529f2b7f0a05a37`; manifest changes to `9d42653f956d0a7156e33e48cd1f9871a512421c4b5d2f3a278818c8f763daad`.
- Boundary PR22: 24/32 cases lose the source. 12 are eviction-at-`persist()` (49/50 do not evict), 4 are init-prune for 101 historical records, 8 are manifest fault / simulated write failure classes. Full per-case hashes and states are in `artifacts/boundary-cases.json`.
- Cross: in both A↔B orders the publisher's same-name, same-size, different-content product keeps its hash and record state; PR22 only removes the paused role's cancel staging dir. The deliberate path-reuse case is explicitly marked `constructed: true`: PR22 deleted the replacement file with before hash `487ffaa1eef8a5679538ebe0aa0b683f5b3cfb042b607b499c134dc42d8e29d5`.
- Process interruption: all six children reached their marker. Product-write kill point produced a valid product then a second export after restart (duplicate export, correct content) in both versions. PR22 pre-cleanup kill retained source at kill time but lost it after restart+recovery persistence; this is reported separately from pure simulated faults.

## Test patch and reproduction files

- Test-only patch: `batch-A-tests.patch` (934 added diff lines; no product code).
- Harness: `tests/independent_a_tests.py`; runners `tests/run_baseline.sh`, `tests/run_all.sh`; summarizer `tests/summarize.py`; patch generator `tests/make_patch.py`.
- Command ledger with exit codes and elapsed times: `commands-final.txt`.
- Isolated copies contain only `internal/cage/desktop-downloads.py` from the two commits; code SHA-256 values verified.

## Untested items / limitations

1. Real Chromium/Windows inotify event stream and GUI prompt/window list were not driven; cancellation used a synthetic inotify event pipe, and publish used `retry()`/`save()`/`resolve_open()` directly.
2. Randomized seed fuzzing (the 100/1000-seed suggestion in the task note) was not run; this batch used fixed deterministic matrices. Seeds/order are recorded above.
3. Real disk-full and permission changes were not made; those errors are simulated exceptions only.
4. Real browser-download line (`browser-downloads.mjs` / `save-download.py`) is out of batch A and was not tested.
5. Path reuse is constructed by writing B's file into A's exact staging path; it is not evidence of a normal two-account flow.
6. For TARGET there is no cleanup hook, so the "pre-cleanup" kill point used a test-side marker before `persist()`; PR22 used its real `_remove_staging_dir` hook.

Host evidence root: `<home>\OneDrive/<docs>\deepseek-harness\default-workspace\r3-joint\evidence\A\` (WSL path `<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A/`).
