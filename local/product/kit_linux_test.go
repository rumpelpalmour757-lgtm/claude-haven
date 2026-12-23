package main

func kitPythonPaths(home string) []string {
	return []string{"/usr/local/bin/python3", "/usr/bin/python3"}
}
func kitInterpreter(path string) bool { return true }
func kitTrustHint(path string) string { return "仅供离线测试" }
