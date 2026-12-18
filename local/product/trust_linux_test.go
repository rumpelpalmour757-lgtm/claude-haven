package main

import "os/exec"

// The Linux console fixture must never launch external clients.
func startCheckedCLI(home, path string, c *exec.Cmd) error { return errLaunchChanged }
