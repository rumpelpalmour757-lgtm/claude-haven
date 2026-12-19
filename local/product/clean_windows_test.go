//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeCacheFixture(t *testing.T, home, rel, data string) string {
	t.Helper()
	path := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	item, err := cacheFingerprint(f)
	if err != nil {
		t.Fatalf("cacheFingerprint: %v", err)
	}
	return item.digest
}

func TestCacheUniqueRejectsHardlinks(t *testing.T) {
	dir := t.TempDir()
	one := filepath.Join(dir, "one.bin")
	two := filepath.Join(dir, "two.bin")
	if err := os.WriteFile(one, []byte("cache-one"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(one)
	if err != nil {
		t.Fatal(err)
	}
	if !cacheUnique(f) {
		f.Close()
		t.Fatal("single-link file rejected")
	}
	f.Close()
	if err := os.Link(one, two); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	for _, path := range []string{one, two} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		unique := cacheUnique(f)
		f.Close()
		if unique {
			t.Fatalf("hardlinked file %s accepted as unique", filepath.Base(path))
		}
	}
}

func TestCacheMoveExclusiveWindows(t *testing.T) {
	home := t.TempDir()
	rel := cacheItem{label: cacheLabels[0]}.original()
	digest := writeCacheFixture(t, home, rel, "synthetic cache payload")
	batch := "20260101-000000.000000000-0123456789abcdef0123"
	destRel := filepath.Join(cacheShelf, batch, "changelog.md-"+digest)
	if err := os.MkdirAll(filepath.Join(home, filepath.Dir(destRel)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cacheMoveExclusive(home, rel, destRel, digest); err != nil {
		t.Fatalf("move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, rel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still present or wrong error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, destRel))
	if err != nil || string(data) != "synthetic cache payload" {
		t.Fatalf("moved content = %q err=%v", data, err)
	}
}

func TestCacheMoveExclusiveWrongDigestKeepsSource(t *testing.T) {
	home := t.TempDir()
	rel := cacheItem{label: cacheLabels[1]}.original()
	_ = writeCacheFixture(t, home, rel, "keep-me")
	destRel := filepath.Join(cacheShelf, "20260101-000000.000000000-0123456789abcdef0123", "stats-cache.json-dead")
	if err := os.MkdirAll(filepath.Join(home, filepath.Dir(destRel)), 0o700); err != nil {
		t.Fatal(err)
	}
	err := cacheMoveExclusive(home, rel, destRel, "0000000000000000000000000000000000000000000000000000000000000000")
	if !errors.Is(err, errCacheUnsafe) {
		t.Fatalf("wrong digest error = %v", err)
	}
	data, rerr := os.ReadFile(filepath.Join(home, rel))
	if rerr != nil || string(data) != "keep-me" {
		t.Fatalf("source changed after rejected move: %q err=%v", data, rerr)
	}
}
