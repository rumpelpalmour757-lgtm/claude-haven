package main

// ShellExecuteW returns an HINSTANCE-like value: values greater than 32
// indicate success, while 0..32 are error codes (32 is SE_ERR_SHARE).
// The Win32 wrapper may hide this when GetLastError is zero, so callers must
// never judge the request by a nil Go error alone.
func shellExecuteSucceeded(result uintptr) bool {
	return result > 32
}
