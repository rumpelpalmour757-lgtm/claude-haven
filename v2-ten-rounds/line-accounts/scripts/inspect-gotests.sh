#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
echo '--- account lock test names ---'
grep -n '^func Test' internal/workbench/account_lock_exhaustive_test.go | sed -n '1,120p'
echo '--- AB QA test names ---'
grep -n '^func Test' internal/workbench/account_ab_qa_test.go | sed -n '1,120p'
echo '--- recovery test names ---'
grep -n '^func Test' internal/workbench/account_recovery_test.go | sed -n '1,120p'
echo '--- agent native claim tests ---'
grep -n '^func Test' internal/workbench/agent_native_claim_test.go | sed -n '1,120p'
echo '--- browser profile test names ---'
grep -n '^func Test' internal/workbench/browser_profiles.go internal/workbench/claude_accounts_test.go | sed -n '1,160p'
