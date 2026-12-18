package main

import (
	"path/filepath"
	"regexp"
	"strings"
)

type cacheOwner uint8

const (
	cacheUnknown cacheOwner = iota
	cacheCurrent
	cacheOther
)

// Match executable names, never arguments. A system Node runtime can run
// unrelated work, but we cannot safely distinguish it from a CLI wrapper.
// On macOS a native CLI resolved through a version symlink can have just the
// version as its kernel process name. Unknown wrappers can still be missed.
var cacheExecutable = regexp.MustCompile(`^(claude([ ._-].*)?|node(js)?([._-]?[0-9].*)?|[0-9]+\.[0-9]+\.[0-9]+([-+].*)?)$`)

// A listing missing this process cannot be trusted. Only evaluate the
// executable name after excluding accounts known to be unrelated.
type cacheActivity struct{ sawSelf bool }

func (a *cacheActivity) busy(owner cacheOwner, self bool, getName func() string) bool {
	if self {
		if owner != cacheCurrent {
			return true
		}
		a.sawSelf = true
		return false
	}
	if owner == cacheOther {
		return false
	}
	executable := getName()
	if executable == "" {
		return owner == cacheCurrent
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(executable)), ".exe")
	return cacheExecutable.MatchString(name)
}
