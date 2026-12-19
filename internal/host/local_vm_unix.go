//go:build !windows

package host

func ClaimLocalVM(string) error { return nil }
