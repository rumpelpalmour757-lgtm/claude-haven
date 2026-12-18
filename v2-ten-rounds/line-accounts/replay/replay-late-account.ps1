#!/usr/bin/env pwsh
$ErrorActionPreference = 'Stop'
$root = Join-Path $PSScriptRoot '..'
$node = 'C:\Program Files\nodejs\node.exe'

# Shortest reproduction for V2-ACCT-001/002/003. Expected: 4 tests, 4 failures.
& $node --test (Join-Path $root 'cases/ui-pr19/v2-account-late.test.mjs')

# Comparison version. Expected: same 4 failures.
& $node --test (Join-Path $root 'cases/ui-pr13/v2-account-late.test.mjs')
