package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func setup(t *testing.T) (session, session, string) {
	t.Helper()
	parent := t.TempDir()
	master := session{filepath.Join(parent, "OwnerSecret"), "a", false}
	work := session{filepath.Join(parent, "Test User"), "b", true}
	for _, s := range []session{master, work} {
		if e := os.Mkdir(s.home, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := master.prepare(); e != nil {
		t.Fatal(e)
	}
	return master, work, filepath.Join(master.home, vault, sample)
}
func TestPrivateFolderIsRechecked(t *testing.T) {
	a, _, f := setup(t)
	if e := a.prepare(); e != nil {
		t.Fatal(e)
	}
	if os.Chmod(filepath.Dir(f), 0755) != nil || a.prepare() == nil {
		t.Fatal("must stop on insecure existing folder")
	}
	i, _ := os.Stat(filepath.Dir(f))
	if i.Mode().Perm() != 0755 {
		t.Fatal("modified existing permissions")
	}
}
func TestExistingSampleIsNotOverwritten(t *testing.T) {
	a, _, f := setup(t)
	_ = os.WriteFile(f, []byte("mock"), 0600)
	if a.prepare() == nil || !checkContents(f, "mock") {
		t.Fatal("overwrote file")
	}
}
func TestReadableMustFail(t *testing.T) {
	_, w, _ := setup(t)
	v, e := w.check("OwnerSecret")
	if !errors.Is(e, canRead) || v.ok() {
		t.Fatalf("public sample passed: %v", e)
	}
	if _, e = os.Lstat(filepath.Join(w.home, workspace)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("created work directory on failure")
	}
}
func TestMissingMustFail(t *testing.T) {
	_, w, f := setup(t)
	if os.Remove(f) != nil {
		t.Fatal("setup")
	}
	for _, n := range []string{"OwnerSecret", "missing", "..", "Test User"} {
		v, e := w.check(n)
		if v.ok() || e == nil {
			t.Fatal(n)
		}
	}
}
func TestNoSymlinks(t *testing.T) {
	a, w, f := setup(t)
	link := filepath.Join(filepath.Dir(a.home), "Other")
	if os.Symlink(a.home, link) != nil {
		t.Fatal("link")
	}
	if v, e := w.check("Other"); e == nil || v.ok() {
		t.Fatal("accepted alias")
	}
	_ = os.Remove(f)
	if os.Symlink(filepath.Join(w.home, "unknown"), f) != nil || a.prepare() == nil {
		t.Fatal("unsafe write")
	}
	if v, e := w.check("OwnerSecret"); e == nil || v.ok() {
		t.Fatal("accepted symlink")
	}
}
func TestAdminAndMainAreNotWork(t *testing.T) {
	a, w, _ := setup(t)
	w.standard = false
	a.standard = true
	for _, s := range []session{a, w} {
		v, e := s.check("OwnerSecret")
		if v.ok() || !errors.Is(e, wrongUser) {
			t.Fatal("bad identity")
		}
	}
}
func TestAccessDeniedAndPositiveControl(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs ordinary account")
	}
	_, w, f := setup(t)
	if e := os.Chmod(f, 0000); e != nil {
		t.Fatal(e)
	}
	v, e := w.check("OwnerSecret")
	if !v.ok() || e != nil {
		t.Fatalf("denial did not pass: %v", e)
	}
	p := filepath.Join(w.home, workspace)
	if names, e := os.ReadDir(p); e != nil || len(names) != 0 {
		t.Fatal("left control files")
	}
	if w.prepare() == nil {
		t.Fatal("work became primary")
	}
	if os.Chmod(p, 0755) != nil {
		t.Fatal("chmod")
	}
	if v, e = w.check("OwnerSecret"); v.ok() || e == nil {
		t.Fatal("bad work permission accepted")
	}
	if os.Chmod(p, 0700) != nil || os.Chmod(f, 0600) != nil {
		t.Fatal("chmod")
	}
	if v, e = w.check("OwnerSecret"); v.ok() || e == nil {
		t.Fatal("stale success")
	}
}
func TestDirectoryDenialAndLinkGuard(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("ordinary account")
	}
	_, w, f := setup(t)
	d := filepath.Dir(f)
	if os.Chmod(d, 0000) != nil {
		t.Fatal("chmod")
	}
	defer os.Chmod(d, 0700)
	if checkTarget(d) != nil {
		t.Fatal("expected kernel denial at directory")
	}
	if os.Symlink(w.home, filepath.Join(w.home, workspace)) != nil {
		t.Fatal("link")
	}
	if v, e := w.check("OwnerSecret"); v.ok() || e == nil {
		t.Fatal("work symlink accepted")
	}
}
func TestReportNeverOverwrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "report.txt")
	if exclusive(p, "one") != nil || exclusive(p, "two") == nil || !checkContents(p, "one") {
		t.Fatal("overwrote report")
	}
}
