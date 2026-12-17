// SPDX-FileCopyrightText: Copyright The Lima Authors
// SPDX-License-Identifier: Apache-2.0

package qemu

import (
	"runtime"
	"testing"
)

func TestSocketDirKeepsASCIIPaths(t *testing.T) {
	for _, dir := range []string{`<home>\.<wsl-user>-cage\state\lima\a`, "<wsl-home>/.lima/a"} {
		if got := socketDir(dir); got != dir {
			t.Errorf("%q -> %q", dir, got)
		}
	}
	if runtime.GOOS != "windows" {
		if dir := "<wsl-home>/.lima/a"; socketDir(dir) != dir {
			t.Error("only Windows rewrites socket paths")
		}
	}
	if isASCII("<home> || !isASCII(`<home> {
		t.Error("isASCII")
	}
}
