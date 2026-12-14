//go:build !windows

package workbench

// Other platforms enforce the exact numeric local endpoint only.
func controllerPeerOwner(_, _ uint16, _ uint32) bool { return true }
