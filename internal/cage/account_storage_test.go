package cage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func accountStorageFixture(t *testing.T) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), ".nativecage", "a")
	a, b := filepath.Join(root, "aaaaaaaaaaaa"), filepath.Join(root, "bbbbbbbbbbbb")
	for _, p := range []string{a, b} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

func TestAccountStorageSeparateRoots(t *testing.T) {
	a, b := accountStorageFixture(t)
	for _, p := range []string{a, b, a} {
		f, loc, err := AcquireStorageUse(p)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		root, err := ProfileLimaHome(p, loc.Custom)
		if err != nil {
			t.Fatal(err)
		}
		real, err := StoragePhysicalPath(filepath.Join(p, "state", "lima"))
		if err != nil || root != real {
			t.Fatal("wrong root")
		}
		if err = os.MkdirAll(filepath.Join(root, "vm"), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(root, "vm", "lima.yaml"), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccountStorageRefusesAliases(t *testing.T) {
	for _, part := range []string{
		"a-profile", "state", "state/lima", "state/lima/vm",
		"state/lima/vm/disk", "state/lima/vm/lima.yaml", "state/lima/vm/diffdisk",
		"state/lima/vm/disk-hardlink", "state/lima/vm/basedisk", "state/lima/vm/image",
		"environment-storage.lock-hardlink",
	} {
		t.Run(part, func(t *testing.T) {
			a, b := accountStorageFixture(t)
			file := strings.HasSuffix(part, "disk") || strings.HasSuffix(part, "yaml") || strings.HasSuffix(part, "image") || strings.HasSuffix(part, "hardlink")
			loc := strings.TrimSuffix(part, "-hardlink")
			dest := filepath.Join(b, loc)
			link := filepath.Join(a, loc)
			if part == "a-profile" {
				if err := os.Remove(a); err != nil {
					t.Fatal(err)
				}
				link = a
				dest = b
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if file {
				if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(part, "hardlink") {
					if err := os.Link(dest, link); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Symlink(dest, link); err != nil {
					t.Skip("file symlinks unavailable", err)
				}
			} else {
				if err := os.MkdirAll(dest, 0700); err != nil {
					t.Fatal(err)
				}
				if err := linkStorage(link, dest); err != nil {
					t.Fatal(err)
				}
			}
			f, _, err := AcquireStorageUse(a)
			if f != nil {
				f.Close()
			}
			if err == nil || strings.Contains(err.Error(), a) || strings.Contains(err.Error(), b) {
				t.Error("lease accepted redirected storage or exposed path")
			}
			if _, err = ProfileLimaHome(a, false); err == nil {
				t.Error("Lima home accepted redirected storage")
			}
			if _, err = os.Lstat(filepath.Join(b, "environment-storage.lock")); loc != "environment-storage.lock" && !os.IsNotExist(err) {
				t.Error("wrote sibling lock")
			}
			if file {
				if data, err := os.ReadFile(dest); err != nil || string(data) != "untouched" {
					t.Fatal("target changed")
				}
			}
		})
	}
}

func TestAccountStorageRejectsMoves(t *testing.T) {
	for _, name := range []string{pendingFile, locationFile} {
		t.Run(name, func(t *testing.T) {
			a, b := accountStorageFixture(t)
			if err := os.WriteFile(filepath.Join(a, name), []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := validateStorageTarget(a, b, "", "linux"); err != errAccountStorage {
				t.Fatal("accepted custom target")
			}
			if _, err := ProfileLimaHome(a, true); err == nil {
				t.Fatal("accepted custom home")
			}
			if _, err := ProfileLimaHome(a, false); err == nil {
				t.Fatal("ignored relocation marker")
			}
			if name == pendingFile {
				if err := RecoverStorage(t.Context(), a, nil); err == nil || !strings.Contains(err.Error(), "独立账号") {
					t.Fatal("unexpected recovery")
				}
			}
			if data, err := os.ReadFile(filepath.Join(a, name)); err != nil || string(data) != "preserve" {
				t.Fatal("unexpected write")
			}
		})
	}
}

func TestAccountStorageLegacyLocalDisk(t *testing.T) {
	a, _ := accountStorageFixture(t)
	dir := filepath.Join(a, "state", "lima", "vm")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "diffdisk")
	if err := os.WriteFile(old, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("diffdisk", filepath.Join(dir, "disk")); err != nil {
		t.Skip("file symlinks unavailable", err)
	}
	if err := ValidateAccountStorage(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAccountStorage(a); err == nil {
		t.Fatal("accepted dangling disk")
	}
}
