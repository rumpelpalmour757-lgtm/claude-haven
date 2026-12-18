#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
grep -R -n 'func TestAccountEnvironmentSharedProjectVsUnintendedLeakAndRelogin\|func TestAccountEnvironmentFirstReservations\|func TestDesktopRecoveryRejectsNonRegularLock\|func TestHostCLI' internal/workbench/*_test.go | sed -n '1,120p'
