//go:build windows && havenpair

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Only the hosted test driver provisions these short-lived standard logins.
// Each invocation starts a new process. Nothing persists in shared memory.
func TestWindowsPrivatePair(t *testing.T) {
	tag := os.Getenv("HAVEN_PAIR_TAG")
	phase := os.Getenv("HAVEN_PAIR_PHASE")
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !regexp.MustCompile("^[a-f0-9]{12}$").MatchString(tag) {
		t.Fatal("disposable hosted fixture required")
	}
	owner, worker := "HvnA"+tag, "HvnB"+tag
	self, peer := owner, worker
	if strings.HasPrefix(phase, "B_") {
		self, peer = peer, self
	}
	home, id, standard, err := platformAccount()
	if err != nil || !standard || !localControlAccount(id) || id != os.Getenv("HAVEN_PAIR_EXPECT_SID") ||
		!strings.EqualFold(filepath.Base(home), self) || !envOK(home, os.Getenv) {
		t.Fatal("wrong standard login or profile")
	}
	s := session{home: home, id: id, standard: standard}
	if s.validate() != nil {
		t.Fatal("profile validation failed")
	}
	other := filepath.Join(filepath.Dir(home), peer)
	data := filepath.Join(home, ".claude")
	work := filepath.Join(home, workspace)
	// Same relative paths on both sides, with different contents.
	files := []string{"CLAUDE.md", "projects/demo/session.jsonl", "skills/demo/SKILL.md", "hooks/demo.txt", ".credentials.json"}
	caches := []string{"stats-cache.json", "cache/changelog.md"}
	value := func(rel string) string { return self + "-" + rel + "-fixture" }
	seed := func() {
		t.Helper()
		if os.Mkdir(data, 0700) != nil {
			t.Fatal("expected unused synthetic data directory")
		}
		for _, group := range [][]string{files, caches} {
			for _, rel := range group {
				p := filepath.Join(data, rel)
				if os.MkdirAll(filepath.Dir(p), 0700) != nil || exclusive(p, value(rel)) != nil {
					t.Fatalf("cannot seed %s", rel)
				}
			}
		}
	}
	intact := func(parked bool) {
		t.Helper()
		for _, rel := range files {
			if !checkContents(filepath.Join(data, rel), value(rel)) {
				t.Fatalf("protected item changed: %s", rel)
			}
		}
		for _, rel := range caches {
			p := filepath.Join(data, rel)
			if parked {
				if !errors.Is(platformPlain(p), fs.ErrNotExist) {
					t.Fatalf("cache not moved: %s", rel)
				}
			} else if !checkContents(p, value(rel)) {
				t.Fatalf("cache changed: %s", rel)
			}
		}
	}
	// Probe existing paths without creating, truncating, reading or writing
	// another user's contents. Missing files are not evidence of a denial.
	blocked := func(folder, file string) {
		t.Helper()
		if folder != "" {
			file = filepath.Join(folder, file)
		}
		for _, flags := range []int{os.O_RDONLY, os.O_WRONLY} {
			f, openErr := os.OpenFile(filepath.Join(other, file), flags, 0)
			if f != nil {
				f.Close()
			}
			if !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("expected explicit OS denial, file=%s flags=%d opened=%v", filepath.Base(file), flags, openErr == nil)
			}
		}
	}
	checkPeer := func() {
		t.Helper()
		if self == owner {
			blocked(workspace, "work-proof.txt")
		} else {
			blocked(vault, sample)
		}
		for _, rel := range files {
			blocked(".claude", rel)
		}
	}
	checkOwner := func() {
		t.Helper()
		if s.role() != roleOwner || !checkContents(filepath.Join(home, vault, sample), sampleText) {
			t.Fatal("primary sample or ACL changed")
		}
		for _, leaf := range []string{workspace, cacheShelf, backupFolder} {
			if !errors.Is(platformPlain(filepath.Join(home, leaf)), fs.ErrNotExist) {
				t.Fatal("unexpected primary-side artifacts")
			}
		}
		intact(false)
	}
	checkWorker := func() {
		t.Helper()
		v, e := s.checkWorkspace(owner, false)
		if e != nil || !v.ok() || s.role() != roleWork || !checkContents(filepath.Join(work, "work-proof.txt"), value("work")) {
			t.Fatalf("workspace or owner check failed: %v", e)
		}
		if !guardLaunchOK(s) {
			t.Fatal("ordinary user launch precheck failed")
		}
		checkPeer()
	}
	switch phase {
	case "A_seed":
		if s.role() != roleEmpty || s.prepareOwner(func(string) string { return "PRIMARY" }) != nil {
			t.Fatal("primary setup failed")
		}
		seed()
		checkOwner()
	case "B_park":
		if s.role() != roleEmpty {
			t.Fatal("work profile already used")
		}
		checkPeer()
		if _, e := s.checkWorkspace(worker, true); !errors.Is(e, wrongUser) || s.role() != roleEmpty {
			t.Fatal("same-user check not rejected before creating workspace")
		}
		v, e := s.checkWorkspace(owner, true)
		if e != nil || !v.ok() {
			t.Fatalf("cannot create separate workspace: %v", e)
		}
		if exclusive(filepath.Join(work, "work-proof.txt"), value("work")) != nil {
			t.Fatal("own workspace is not writable")
		}
		seed()
		checkWorker()
		intact(false)
		if _, e = cachePark(home); e != nil {
			t.Fatalf("cache park: %v", e)
		}
		intact(true)
		if _, items, e := cacheLatest(home); e != nil || len(items) != len(caches) {
			t.Fatal("expected exactly two verified parked items")
		}
	case "A_during", "A_after":
		checkOwner()
		checkPeer()
		if _, e := s.checkWorkspace(worker, true); !errors.Is(e, wrongUser) {
			t.Fatal("owner incorrectly accepted as a worker")
		}
		checkOwner()
	case "B_recover":
		checkWorker()
		intact(true)
		collision := filepath.Join(data, caches[0])
		if exclusive(collision, "new-cache") != nil {
			t.Fatal("conflict setup failed")
		}
		if _, e := cacheUndo(home); !errors.Is(e, errCacheConflict) || !checkContents(collision, "new-cache") {
			t.Fatal("conflicting restore did not preserve the newer file")
		}
		if !errors.Is(platformPlain(filepath.Join(data, caches[1])), fs.ErrNotExist) {
			t.Fatal("conflicting restore partially applied")
		}
		if os.Remove(collision) != nil {
			t.Fatal("cannot remove synthetic conflict")
		}
		if _, e := cacheUndo(home); e != nil {
			t.Fatalf("cache undo: %v", e)
		}
		intact(false)
		password := []byte("synthetic fixture only " + tag)
		name, e := vaultSave(home, password)
		if e != nil || vaultVerify(home, name, password) != nil {
			t.Fatal("backup verification failed")
		}
		restored, e := vaultRestore(home, name, password)
		if e != nil || filepath.Dir(restored) != filepath.Join(home, backupFolder) {
			t.Fatal("restore outside private backup directory or failed")
		}
		for _, rel := range files {
			p := filepath.Join(restored, rel)
			if rel == ".credentials.json" {
				if !errors.Is(platformPlain(p), fs.ErrNotExist) {
					t.Fatal("excluded credential fixture was restored")
				}
			} else if !checkContents(p, value(rel)) {
				t.Fatalf("restored content mismatch: %s", rel)
			}
		}
		intact(false)
	case "B_after":
		checkWorker()
		intact(false)
		if _, _, e := cacheLatest(home); !errors.Is(e, errCacheNone) {
			t.Fatal("unexpected second restore available")
		}
	default:
		t.Fatal("invalid fixture phase")
	}
}
