package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Refuse links, mixed ownership and writable files. Root-owned installation
// folders such as /Applications can legitimately be admin-group writable.
func macInstallPath(path string, isDir, allowUser bool) (os.FileInfo, bool) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\r\n\x1b") {
		return nil, false
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return nil, false
	}
	fi, e := os.Lstat(path)
	if e != nil || fi.IsDir() != isDir || (!isDir && (!fi.Mode().IsRegular() || fi.Mode()&0111 == 0)) || fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return nil, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || (st.Uid != 0 && (!allowUser || int(st.Uid) != os.Getuid())) || fi.Mode()&0002 != 0 {
		return nil, false
	}
	if fi.Mode()&0020 != 0 && !(isDir && st.Uid == 0 && st.Gid == 80) {
		return nil, false
	}
	// An ACL can add write rights not reflected by the POSIX mode.
	acl, e := macRun("/bin/ls", "-ldne", path)
	if e != nil || macAdditionalACL(acl) {
		return nil, false
	}
	return fi, true
}
func macSigned(path, req string, deep bool) bool {
	if req == "" {
		return false
	}
	args := []string{"--verify", "--strict", "--all-architectures"}
	if deep {
		// Nested helpers generally have their own identifiers. Validate their
		// signed requirements separately from the outer app's exact ID.
		if _, e := macRun("/usr/bin/codesign", "--verify", "--strict", "--all-architectures", "--deep", path); e != nil {
			return false
		}
	}
	args = append(args, "-R="+req, path)
	_, err := macRun("/usr/bin/codesign", args...)
	return err == nil
}

func startCheckedCLI(home, path string, c *exec.Cmd) error {
	h, e := os.Open(path)
	if e != nil {
		return errLaunchChanged
	}
	e = func() error {
		defer h.Close()
		before, e := h.Stat()
		if e != nil || !before.Mode().IsRegular() {
			return errLaunchChanged
		}
		if verified, e := platformCodePath(home); e != nil || verified != path {
			return errLaunchChanged
		}
		now, e := os.Lstat(path)
		if e != nil || !sameLaunchFile(before, now) {
			return errLaunchChanged
		}
		return c.Start()
	}()
	if e != nil {
		return e
	}
	return c.Wait()
}

// Verify the bundle and its primary executable at the same canonical location.
// LaunchServices still accepts a path, not a descriptor.
func macBundleVerified(dir, exe, id, team string, userAllowed bool) bool {
	req := macRequirement(id, team)
	if req == "" || filepath.Base(exe) != exe {
		return false
	}
	binary := filepath.Join(dir, "Contents", "MacOS", exe)
	for _, part := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "Contents"), filepath.Dir(binary)} {
		if _, ok := macInstallPath(part, true, userAllowed); !ok {
			return false
		}
	}
	main, ok := macInstallPath(binary, false, userAllowed)
	if !ok || !macSigned(dir, req, true) {
		return false
	}
	after, ok := macInstallPath(binary, false, userAllowed)
	return ok && sameLaunchFile(main, after)
}
