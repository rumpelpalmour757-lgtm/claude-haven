#!/usr/bin/env bash
printf 'snapshot=%s\n' "$(git -C <workspace>/r3/v2-files-V4-snapshot rev-parse HEAD)"
printf 'start=%s\n' "$(git -C <workspace>/r3/v2-files-V4-pr18-start rev-parse HEAD)"
printf 'merge=%s\n' "$(git -C <workspace>/r3/v2-files-V4-pr18-merge rev-parse HEAD)"
ls -d <workspace>/r3/v2-files-V4-*
