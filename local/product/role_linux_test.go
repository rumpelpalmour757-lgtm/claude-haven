package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFreshStandardMustExplicitlySelectPrimary(t *testing.T) {
	_, w, _ := setup(t)
	if w.role() != roleEmpty {
		t.Fatal("fresh profile not recognized")
	}
	for _, reply := range []string{"1", "", "0", "CONFIRM", "primary", "PRIMARY!"} {
		if w.prepareOwner(func(string) string { return reply }) == nil {
			t.Fatal("ambiguous ownership")
		}
		if _, e := os.Stat(filepath.Join(w.home, vault)); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("created marker")
		}
	}
	if w.prepareOwner(func(string) string { return "PRIMARY" }) != nil || w.role() != roleOwner {
		t.Fatal("standard primary not supported")
	}
	if v, e := w.check("OwnerSecret"); v.ok() || !errors.Is(e, wrongUser) {
		t.Fatal("dual role")
	}
	if w.prepareOwner(func(string) string { t.Fatal("cannot rewrite"); return "" }) != nil {
		t.Fatal("readback failed")
	}
}
func TestRoleRecheckDoesNotOverwrite(t *testing.T) {
	_, w, _ := setup(t)
	p := filepath.Join(w.home, workspace)
	err := w.prepareOwner(func(string) string {
		if os.Mkdir(p, 0700) != nil {
			t.Fatal("fixture")
		}
		return "PRIMARY"
	})
	if err == nil || w.role() != roleWork {
		t.Fatal("work conflict not caught")
	}
	if os.WriteFile(filepath.Join(w.home, vault), []byte("keep"), 0600) != nil {
		t.Fatal("fixture")
	}
	if w.prepareOwner(func(string) string { return "PRIMARY" }) == nil || w.role() != roleUnknown || !checkContents(filepath.Join(w.home, vault), "keep") {
		t.Fatal("ambiguous directory changed")
	}
}
func TestNonEnrollmentCannotCreateWorkspace(t *testing.T) {
	_, w, sampleName := setup(t)
	if os.Chmod(sampleName, 0) != nil {
		t.Fatal("fixture")
	}
	if v, e := w.checkWorkspace("OwnerSecret", false); e == nil || v.ok() || w.role() != roleEmpty {
		t.Fatal("implicit workspace")
	}
	if v, e := w.checkWorkspace("OwnerSecret", true); e != nil || !v.ok() || w.role() != roleWork {
		t.Fatal("explicit enrollment")
	}
	if v, e := w.checkWorkspace("OwnerSecret", false); e != nil || !v.ok() {
		t.Fatal("recheck failed")
	}
}

func TestProbeUsesBothAccountTypeAndPreparedRole(t *testing.T) {
	primary, work, file := setup(t)
	if !primary.probeRole("1") || primary.probeRole("2") || work.probeRole("1") || work.probeRole("2") {
		t.Fatal("role by selection alone")
	}
	if os.Chmod(file, 0) != nil {
		t.Fatal("fixture")
	}
	if v, e := work.checkWorkspace("OwnerSecret", true); e != nil || !v.ok() {
		t.Fatal("fixture not prepared")
	}
	if !work.probeRole("2") || work.probeRole("1") {
		t.Fatal("standard work role")
	}
	work.standard = false
	if work.probeRole("2") || work.probeRole("1") {
		t.Fatal("role change retained")
	}
}
