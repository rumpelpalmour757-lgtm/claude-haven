package main

import (
	"os"
	"path/filepath"
	"strings"
)

func kitPythonPaths(home string) []string {
	// /usr/bin/python3 can be a developer-tools selector rather than the
	// interpreter we would actually run. Do not use it as proof of origin.
	return []string{"/Library/Frameworks/Python.framework/Versions/Current/bin/python3"}
}
func kitInterpreter(path string) bool {
	if !psfFrameworkPath(path) {
		return false
	}
	before, ok := macInstallPath(path, false, false)
	if !ok {
		return false
	}
	for parent := filepath.Dir(path); parent != "/Library"; parent = filepath.Dir(parent) {
		if _, ok := macInstallPath(parent, true, false); !ok {
			return false
		}
	}
	if !macSigned(path, macDevID+` and certificate leaf[subject.OU] = "`+macPSFPublisher+`"`, false) {
		return false
	}
	after, e := os.Lstat(path)
	return e == nil && sameLaunchFile(before, after)
}
func kitTrustHint(path string) string {
	if strings.TrimSpace(path) == "" {
		return "需受信任的 Python.org 系统框架。不会使用开发工具入口、Homebrew 或个人安装。"
	}
	return "已核对 Python.org 框架路径、系统属主和签名团队。未核验全部依赖。来源不明请取消。"
}
