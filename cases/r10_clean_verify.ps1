# Round 10 Clean-Clone Patch Apply, Full Regression & Fresh-Seed Verification
param(
  [string]$Root = (Split-Path -Parent $PSScriptRoot),
  [string]$MirrorRepo = "",
  [string]$NodeModulesSource = "",
  [int]$Seed = 2026121803
)
$ErrorActionPreference = "Continue"
$node = (Get-Command node -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source)
if (-not $node) { $node = Join-Path $env:LOCALAPPDATA "Programs\nodejs\node.exe" }
$npm = Join-Path (Split-Path -Parent $node) "npm.cmd"
$env:PATH = "$(Split-Path -Parent $node);$env:PATH"

if (-not $MirrorRepo) {
  $MirrorRepo = Join-Path $env:USERPROFILE ".gemini\antigravity\scratch\nativecage-opt"
}
if (-not $NodeModulesSource) {
  $NodeModulesSource = Join-Path $MirrorRepo "ui\node_modules"
}

$tmpBase = Join-Path ([System.IO.Path]::GetTempPath()) ("haven-v2-r10-clean-" + [Guid]::NewGuid().ToString("N").Substring(0, 8))
New-Item -ItemType Directory -Path $tmpBase -Force | Out-Null

$logPath = Join-Path $Root "evidence\batch-r10-clean-apply.log"
$metaPath = Join-Path $Root "evidence\batch-r10-clean-apply.meta.json"
$runsPath = Join-Path $Root "runs.jsonl"
$logLines = New-Object System.Collections.Generic.List[string]
$runRows = New-Object System.Collections.Generic.List[object]

function Add-Log([string]$line) {
  $logLines.Add($line)
  Write-Output $line
}

function Run-Step([string]$label, [scriptblock]$action) {
  $sw = [System.Diagnostics.Stopwatch]::StartNew()
  $out = & $action 2>&1 | Out-String
  $code = $LASTEXITCODE
  $sw.Stop()
  $tail = ($out.Trim() -split "`r?`n" | Select-Object -Last 6) -join " | "
  Add-Log ("[{0}] {1} exit={2} ms={3} :: {4}" -f ($(if ($code -eq 0) { "PASS" } else { "FAIL" }), $label, $code, $sw.ElapsedMilliseconds, $tail))
  return @{ code = $code; ms = $sw.ElapsedMilliseconds; tail = $tail }
}

$a1Patch = Join-Path $Root "patches\a1-pr19-account-events.patch"
$a2Patch = Join-Path $Root "patches\a2-pr18-profile-notices.patch"
$a1Sha = (Get-FileHash $a1Patch -Algorithm SHA256).Hash.ToLower()
$a2Sha = (Get-FileHash $a2Patch -Algorithm SHA256).Hash.ToLower()

try {
  # ---- 1. Clean #19 (0a9f2a3) + A1 patch ----
  $dir19 = Join-Path $tmpBase "clean-pr19"
  git clone -q --no-hardlinks --shared $MirrorRepo $dir19
  if ($LASTEXITCODE -ne 0) { throw "git clone pr19 failed" }
  git -C $dir19 remote remove origin
  git -C $dir19 checkout -q --detach 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
  if ($LASTEXITCODE -ne 0) { throw "git checkout pr19 failed" }
  cmd /c mklink /J "$dir19\ui\node_modules" "$NodeModulesSource" | Out-Null

  $t0 = Get-Date
  $s1 = Run-Step "A1:git-apply-check" { git -C $dir19 apply --check $a1Patch }
  $s2 = Run-Step "A1:git-apply" { git -C $dir19 apply $a1Patch }
  $s3 = Run-Step "A1:account-lock.test.mjs" { & $node --test "$dir19\ui\src\account-lock.test.mjs" }
  $s4 = Run-Step "A1:npm-test" { & $npm --prefix "$dir19\ui" test }
  $s5 = Run-Step "A1:npm-lint" { & $npm --prefix "$dir19\ui" run lint }
  $s6 = Run-Step "A1:npm-build" { & $npm --prefix "$dir19\ui" run build }
  $s7 = Run-Step "A1:r3-fresh-seed" { & $node "$Root\cases\a1_controller_driver.mjs" --worktree $dir19 --phase candidate --round 3 --batch r10-a1-r3 --patch-hash $a1Sha --seed $Seed --out-log "$tmpBase\a1-r3.log" --out-runs "$tmpBase\a1-r3.jsonl" }
  $s8 = Run-Step "A1:r4-fresh-seed" { & $node "$Root\cases\a1_controller_driver.mjs" --worktree $dir19 --phase candidate --round 4 --batch r10-a1-r4 --patch-hash $a1Sha --seed $Seed --out-log "$tmpBase\a1-r4.log" --out-runs "$tmpBase\a1-r4.jsonl" }
  $s9 = Run-Step "A1:cdp-smoke-fresh-seed" { & $node "$Root\cases\v2_browser_driver.mjs" --worktree $dir19 --phase candidate --mode smoke --round 10 --batch r10-a1-cdp --patch-hash $a1Sha --seed $Seed --out-log "$tmpBase\a1-cdp.log" --out-runs "$tmpBase\a1-cdp.jsonl" --expect-pass }
  $a1Ok = ($s1.code -eq 0 -and $s2.code -eq 0 -and $s3.code -eq 0 -and $s4.code -eq 0 -and $s5.code -eq 0 -and $s6.code -eq 0 -and $s7.code -eq 0 -and $s8.code -eq 0 -and $s9.code -eq 0)
  $a1Ms = [Math]::Round(((Get-Date) - $t0).TotalMilliseconds, 1)

  $runRows.Add([ordered]@{
    run_id = "batch-r10-clean-apply-A1"
    case_id = "R10-CLEAN-APPLY-AND-REGRESS"
    sub_id = "clean_apply_A1_pr19"
    round = 10
    domain = "baseline"
    commit = "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707"
    patch_hash = $a1Sha
    seed = $Seed
    input_hash = "r10cleanpr19a1v2"
    semantic_key = "r10:clean-apply-A1-pr19"
    event_order = "clone->apply->unit->npm_test->lint->build->r3->r4->cdp_smoke"
    entrypoint = "cases/r10_clean_verify.ps1"
    assertion_id = "A-R10-FINAL"
    expected = "all_9_steps_exit_0"
    observed = (ConvertTo-Json @{ apply = $s2.code; unit = $s3.code; npmTest = $s4.code; lint = $s5.code; build = $s6.code; r3 = $s7.code; r4 = $s8.code; cdp = $s9.code } -Compress)
    status = $(if ($a1Ok) { "pass" } else { "fail" })
    duration_ms = $a1Ms
    batch_id = "batch-r10-clean-apply"
    evidence_ref = "evidence/batch-r10-clean-apply.log"
    phase = "candidate"
    execution_layer = "real_browser_cdp"
    is_rerun = $true
  })

  # ---- 2. Clean #18 (4a97141) + A2 patch ----
  $dir18 = Join-Path $tmpBase "clean-pr18"
  git clone -q --no-hardlinks --shared $MirrorRepo $dir18
  if ($LASTEXITCODE -ne 0) { throw "git clone pr18 failed" }
  git -C $dir18 remote remove origin
  git -C $dir18 checkout -q --detach 4a97141a3abaf4bc02fc527aca965766313ee589
  if ($LASTEXITCODE -ne 0) { throw "git checkout pr18 failed" }
  cmd /c mklink /J "$dir18\ui\node_modules" "$NodeModulesSource" | Out-Null

  $t1 = Get-Date
  $p1 = Run-Step "A2:git-apply-check" { git -C $dir18 apply --check $a2Patch }
  $p2 = Run-Step "A2:git-apply" { git -C $dir18 apply $a2Patch }
  $p3 = Run-Step "A2:browser-profile-notices.test.mjs" { & $node --test "$dir18\ui\src\browser-profile-notices.test.mjs" }
  $p4 = Run-Step "A2:npm-test" { & $npm --prefix "$dir18\ui" test }
  $p5 = Run-Step "A2:npm-lint" { & $npm --prefix "$dir18\ui" run lint }
  $p6 = Run-Step "A2:npm-build" { & $npm --prefix "$dir18\ui" run build }
  $p7 = Run-Step "A2:r6-driver-fresh-seed" { & $node "$Root\cases\a2_profiles_driver.mjs" --worktree $dir18 --phase candidate --batch r10-a2-drv --patch-hash $a2Sha --seed $Seed --out-log "$tmpBase\a2-drv.log" --out-runs "$tmpBase\a2-drv.jsonl" --expect-pass }
  $p8 = Run-Step "A2:r6-cdp-fresh-seed" { & $node "$Root\cases\a2_profiles_cdp.mjs" --worktree $dir18 --phase candidate --batch r10-a2-cdp --patch-hash $a2Sha --seed $Seed --out-log "$tmpBase\a2-cdp.log" --out-runs "$tmpBase\a2-cdp.jsonl" --expect-pass }
  $a2Ok = ($p1.code -eq 0 -and $p2.code -eq 0 -and $p3.code -eq 0 -and $p4.code -eq 0 -and $p5.code -eq 0 -and $p6.code -eq 0 -and $p7.code -eq 0 -and $p8.code -eq 0)
  $a2Ms = [Math]::Round(((Get-Date) - $t1).TotalMilliseconds, 1)

  $runRows.Add([ordered]@{
    run_id = "batch-r10-clean-apply-A2"
    case_id = "R10-CLEAN-APPLY-AND-REGRESS"
    sub_id = "clean_apply_A2_pr18"
    round = 10
    domain = "baseline"
    commit = "4a97141a3abaf4bc02fc527aca965766313ee589"
    patch_hash = $a2Sha
    seed = $Seed
    input_hash = "r10cleanpr18a2v2"
    semantic_key = "r10:clean-apply-A2-pr18"
    event_order = "clone->apply->unit->npm_test->lint->build->r6_drv->r6_cdp"
    entrypoint = "cases/r10_clean_verify.ps1"
    assertion_id = "A-R10-FINAL"
    expected = "all_8_steps_exit_0"
    observed = (ConvertTo-Json @{ apply = $p2.code; unit = $p3.code; npmTest = $p4.code; lint = $p5.code; build = $p6.code; drv = $p7.code; cdp = $p8.code } -Compress)
    status = $(if ($a2Ok) { "pass" } else { "fail" })
    duration_ms = $a2Ms
    batch_id = "batch-r10-clean-apply"
    evidence_ref = "evidence/batch-r10-clean-apply.log"
    phase = "candidate"
    execution_layer = "real_browser_cdp"
    is_rerun = $true
  })

  # ---- 3. A3 read-only invariant check ----
  $t2 = Get-Date
  $a3Dirty = (git -C "$Root\worktrees\pr18-a3" status --short | Out-String).Trim()
  $a3Head = (git -C "$Root\worktrees\pr18-a3" rev-parse HEAD | Out-String).Trim()
  $a3Ok = ($a3Dirty -eq "" -and $a3Head -eq "4a97141a3abaf4bc02fc527aca965766313ee589")
  $a3Ms = [Math]::Round(((Get-Date) - $t2).TotalMilliseconds, 1)
  Add-Log ("[{0}] A3:readonly-integrity head={1} dirty='{2}'" -f ($(if ($a3Ok) { "PASS" } else { "FAIL" }), $a3Head, $a3Dirty))

  $runRows.Add([ordered]@{
    run_id = "batch-r10-clean-apply-A3"
    case_id = "R10-CLEAN-APPLY-AND-REGRESS"
    sub_id = "readonly_verify_A3_pr18"
    round = 10
    domain = "baseline"
    commit = "4a97141a3abaf4bc02fc527aca965766313ee589"
    patch_hash = "none_readonly_baseline"
    seed = $Seed
    input_hash = "r10readonlya3pr18"
    semantic_key = "r10:readonly-A3-pr18"
    event_order = "git_status->git_head_check"
    entrypoint = "cases/r10_clean_verify.ps1"
    assertion_id = "A-R10-FINAL"
    expected = "pr18_a3_clean_untouched_head_4a97141"
    observed = (ConvertTo-Json @{ head = $a3Head; dirty = $a3Dirty; g2Received = $false } -Compress)
    status = $(if ($a3Ok) { "pass" } else { "fail" })
    duration_ms = $a3Ms
    batch_id = "batch-r10-clean-apply"
    evidence_ref = "evidence/batch-r10-clean-apply.log"
    phase = "baseline_a3"
    execution_layer = "real_unit_test"
    is_rerun = $true
  })

  [System.IO.File]::WriteAllText($logPath, ($logLines -join "`n") + "`n", (New-Object System.Text.UTF8Encoding($false)))
  $logSha = (Get-FileHash $logPath -Algorithm SHA256).Hash.ToLower()
  foreach ($r in $runRows) { $r["evidence_sha256"] = $logSha }

  $jsonlLines = ($runRows | ForEach-Object { ConvertTo-Json $_ -Compress }) -join "`n"
  [System.IO.File]::AppendAllText($runsPath, $jsonlLines + "`n", (New-Object System.Text.UTF8Encoding($false)))

  $passCnt = ($runRows | Where-Object { $_.status -eq "pass" }).Count
  $failCnt = $runRows.Count - $passCnt
  $metaObj = [ordered]@{
    batch_id = "batch-r10-clean-apply"
    round = 10
    phase = "candidate"
    log_path = "evidence/batch-r10-clean-apply.log"
    log_sha256 = $logSha
    counts = [ordered]@{ pass = $passCnt; fail = $failCnt; error = 0; skip = 0; blocked = 0; not_run = 0 }
  }
  [System.IO.File]::WriteAllText($metaPath, (ConvertTo-Json $metaObj -Depth 4) + "`n", (New-Object System.Text.UTF8Encoding($false)))

  Write-Output ("R10_SUMMARY pass={0} fail={1}" -f $passCnt, $failCnt)
  if ($failCnt -gt 0) { exit 1 }
} finally {
  # Remove junctions safely before deleting temp clone dir
  if (Test-Path "$tmpBase\clean-pr19\ui\node_modules") { cmd /c rmdir "$tmpBase\clean-pr19\ui\node_modules" | Out-Null }
  if (Test-Path "$tmpBase\clean-pr18\ui\node_modules") { cmd /c rmdir "$tmpBase\clean-pr18\ui\node_modules" | Out-Null }
  Remove-Item $tmpBase -Recurse -Force -ErrorAction SilentlyContinue
}
