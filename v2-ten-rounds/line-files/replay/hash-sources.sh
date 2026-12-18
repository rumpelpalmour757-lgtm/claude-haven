#!/usr/bin/env bash
printf 'version\tdesktop-downloads\tbrowser-downloads\tsave-download\tbrowser-uploads\tbrowser-profiles\n'
for v in W24 W25 W26 W29 W32 main G G_baseline desktop_isolation network resume p0_test files_test; do
  d="<home>/r3/v2-files-$v"
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' \
    "$v" \
    "$(sha256sum "$d/internal/cage/desktop-downloads.py" | cut -d' ' -f1 | cut -c1-12)" \
    "$(sha256sum "$d/internal/cage/browser-downloads.mjs" | cut -d' ' -f1 | cut -c1-12)" \
    "$(sha256sum "$d/internal/cage/save-download.py" | cut -d' ' -f1 | cut -c1-12)" \
    "$(sha256sum "$d/internal/cage/browser-uploads.mjs" | cut -d' ' -f1 | cut -c1-12)" \
    "$(sha256sum "$d/internal/cage/browser-profiles.mjs" | cut -d' ' -f1 | cut -c1-12)"
done
