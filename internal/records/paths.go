package records

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var ErrPath = errors.New("invalid directory")

type pathOps struct {
	stat         func(string) (fs.FileInfo, error)
	lstat        func(string) (fs.FileInfo, error)
	readlink     func(string) (string, error)
	evalSymlinks func(string) (string, error)
	sameFile     func(fs.FileInfo, fs.FileInfo) bool
}

var osPathOps = pathOps{
	stat:         os.Stat,
	lstat:        os.Lstat,
	readlink:     os.Readlink,
	evalSymlinks: filepath.EvalSymlinks,
	sameFile:     os.SameFile,
}

func (ops pathOps) stepDirInfo(path string) (fs.FileInfo, error) {
	info, err := ops.lstat(path)
	if err != nil {
		return nil, ErrPath
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, ErrPath
	}
	if info.IsDir() {
		return info, nil
	}
	// Non-symlink directory surrogates (such as Windows mounted volume folders)
	// report irregular mode on Lstat while Stat opens the mounted root directory.
	sinfo, serr := ops.stat(path)
	if serr != nil || !sinfo.IsDir() {
		return nil, ErrPath
	}
	return sinfo, nil
}

func (ops pathOps) verifyResolved(candidate string, target fs.FileInfo) (string, fs.FileInfo, bool) {
	if candidate == "" || candidate != filepath.Clean(candidate) || !filepath.IsAbs(candidate) {
		return "", nil, false
	}
	info, err := ops.stepDirInfo(candidate)
	if err != nil || !ops.sameFile(target, info) {
		return "", nil, false
	}
	return candidate, info, true
}

// walkSymlinksExact resolves symlinks component by component without rewriting
// the case of non-symlink path entries. It is used when EvalSymlinks normalizes
// a component onto a distinct case-sensitive sibling entry.
func (ops pathOps) walkSymlinksExact(path string) (string, error) {
	volLen := len(filepath.VolumeName(path))
	sep := string(os.PathSeparator)
	if volLen < len(path) && os.IsPathSeparator(path[volLen]) {
		volLen++
	} else {
		return "", ErrPath
	}
	vol := path[:volLen]
	dest := vol
	linksWalked := 0

	for start, end := volLen, volLen; start < len(path); start = end {
		for start < len(path) && os.IsPathSeparator(path[start]) {
			start++
		}
		end = start
		for end < len(path) && !os.IsPathSeparator(path[end]) {
			end++
		}
		if end == start {
			break
		}
		seg := path[start:end]
		if seg == "." {
			continue
		}
		if seg == ".." {
			r := len(dest) - 1
			for r >= volLen && !os.IsPathSeparator(dest[r]) {
				r--
			}
			if r < volLen {
				dest = vol
			} else {
				dest = dest[:r]
			}
			continue
		}

		if len(dest) > volLen && !os.IsPathSeparator(dest[len(dest)-1]) {
			dest += sep
		}
		dest += seg

		fi, err := ops.lstat(dest)
		if err != nil {
			return "", ErrPath
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			if !fi.IsDir() {
				sfi, serr := ops.stat(dest)
				if serr != nil || !sfi.IsDir() {
					return "", ErrPath
				}
			}
			continue
		}

		linksWalked++
		if linksWalked > 255 {
			return "", ErrPath
		}
		target, err := ops.readlink(dest)
		if err != nil || target == "" {
			return "", ErrPath
		}
		tail := path[end:]
		v := len(filepath.VolumeName(target))
		switch {
		case v > 0:
			if v >= len(target) || !os.IsPathSeparator(target[v]) {
				return "", ErrPath
			}
			path = target + tail
			volLen = v + 1
			vol = path[:volLen]
			dest = vol
			end = volLen
		case os.IsPathSeparator(target[0]):
			origVol := filepath.VolumeName(dest)
			path = origVol + target + tail
			volLen = len(origVol) + 1
			vol = path[:volLen]
			dest = vol
			end = volLen
		default:
			r := len(dest) - 1
			for r >= volLen && !os.IsPathSeparator(dest[r]) {
				r--
			}
			if r < volLen {
				dest = vol
			} else {
				dest = dest[:r]
			}
			path = target + tail
			end = 0
		}
	}
	return filepath.Clean(dest), nil
}

func (ops pathOps) resolveDirectory(name string) (string, fs.FileInfo, error) {
	if name == "" || name != filepath.Clean(name) || !filepath.IsAbs(name) {
		return "", nil, ErrPath
	}
	target, err := ops.stat(name)
	if err != nil || !target.IsDir() {
		return "", nil, ErrPath
	}
	if real, err := ops.evalSymlinks(name); err == nil {
		if resolved, info, ok := ops.verifyResolved(real, target); ok {
			return resolved, info, nil
		}
	}
	exact, err := ops.walkSymlinksExact(name)
	if err != nil {
		return "", nil, ErrPath
	}
	resolved, info, ok := ops.verifyResolved(exact, target)
	if !ok {
		return "", nil, ErrPath
	}
	now, err := ops.stat(name)
	if err != nil || !now.IsDir() || !ops.sameFile(target, now) {
		return "", nil, ErrPath
	}
	return resolved, info, nil
}

func resolveDirectory(name string) (string, fs.FileInfo, error) {
	return osPathOps.resolveDirectory(name)
}

// Directory resolves an existing absolute directory. It does not hold it open.
func Directory(name string) (string, error) {
	real, _, err := resolveDirectory(name)
	return real, err
}

func contains(base, item string) bool {
	if base == "" || item == "" {
		return false
	}
	rel, err := filepath.Rel(base, item)
	return err == nil && rel != "" && rel != "." &&
		!filepath.IsAbs(rel) && filepath.VolumeName(rel) == "" &&
		rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (ops pathOps) hasAncestor(target fs.FileInfo, path string) (bool, error) {
	for cur := path; ; {
		parent := filepath.Dir(cur)
		if parent == cur || !contains(parent, cur) {
			return false, nil
		}
		info, err := ops.stepDirInfo(parent)
		if err != nil {
			return false, err
		}
		if ops.sameFile(target, info) {
			return true, nil
		}
		cur = parent
	}
}

func (ops pathOps) overlap(left, right string) (bool, error) {
	a, infoA, err := ops.resolveDirectory(left)
	if err != nil {
		return false, err
	}
	b, infoB, err := ops.resolveDirectory(right)
	if err != nil {
		return false, err
	}
	if ops.sameFile(infoA, infoB) {
		return true, nil
	}
	ab, err := ops.hasAncestor(infoA, b)
	if err != nil || ab {
		return ab, err
	}
	return ops.hasAncestor(infoB, a)
}

// Overlap reports equality or containment in either direction.
// A lookup failure is not evidence that two paths are disjoint.
func Overlap(left, right string) (bool, error) {
	return osPathOps.overlap(left, right)
}
