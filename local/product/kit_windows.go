package main

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func kitOSVars(home string) []string {
	root, e := windows.GetWindowsDirectory()
	if e != nil {
		return nil
	}
	sys, e := windows.GetSystemDirectory()
	if e != nil {
		return nil
	}
	ps := filepath.Join(sys, "WindowsPowerShell", "v1.0")
	local := filepath.Join(home, "AppData", "Local")
	temp := filepath.Join(local, "Temp")
	return []string{"SystemRoot=" + root, "WINDIR=" + root, "USERPROFILE=" + home, "HOME=" + home, "APPDATA=" + filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA=" + local, "TEMP=" + temp, "TMP=" + temp, "COMSPEC=" + filepath.Join(sys, "cmd.exe"), "PSModulePath=" + filepath.Join(ps, "Modules"), "PATH=" + sys + ";" + ps + ";" + root}
}
func kitPythonPaths(home string) []string {
	pf, e := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if e != nil || !localVerifierPath(pf) || !kitPlainParents(pf) {
		return nil
	}
	var paths []string
	for _, n := range []string{"315", "314", "313", "312", "311", "310"} {
		paths = append(paths, filepath.Join(pf, "Python"+n, "python.exe"))
	}
	return paths
}

func kitInterpreter(path string) bool {
	eligible := false
	for _, candidate := range kitPythonPaths("") {
		if strings.EqualFold(candidate, path) {
			eligible = true
			break
		}
	}
	if !eligible || !kitPlainParents(path) {
		return false
	}
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() || !verifyWinFile(path, pythonPublisher) {
		return false
	}
	after, e := os.Lstat(path)
	return e == nil && sameLaunchFile(fi, after) && kitPlainParents(path)
}
func kitTrustHint(path string) string {
	if path == "" {
		return "需安装在 Program Files 的 Python.org 系统版。不会运行个人目录里的解释器。"
	}
	return "已核对系统安装目录、Python Software Foundation 签名和本机证书链。未核验全部依赖。来源不明请取消。"
}
